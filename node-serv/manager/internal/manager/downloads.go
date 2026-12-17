package manager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var segment = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,191}$")

func validRepo(repo string) bool {
	parts := strings.Split(repo, "/")
	return len(parts) == 2 && segment.MatchString(parts[0]) && segment.MatchString(parts[1])
}
func gguf(f string) bool {
	return segment.MatchString(f) && strings.HasSuffix(strings.ToLower(f), ".gguf")
}

type taskError string

func (e taskError) Error() string { return string(e) }

var conflict = errors.New("resource conflict")
var invalid = errors.New("invalid input")

func (m *Manager) modelPath(file string) string { return filepath.Join(m.dir, "models", file) }
func (m *Manager) index(file, catalog, quant string) (Model, error) {
	if !gguf(file) {
		return Model{}, invalid
	}
	path := m.modelPath(file)
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return Model{}, invalid
	}
	f, e := os.Open(path)
	if e != nil {
		return Model{}, e
	}
	defer f.Close()
	if !magic(f) {
		return Model{}, invalid
	}
	for _, v := range m.Models {
		if strings.EqualFold(v.File, file) {
			return v, nil
		}
	}
	v := Model{ID(), file, info.Size(), catalog, quant}
	m.Models[v.Id] = v
	return v, nil
}
func magic(f *os.File) bool {
	var b [8]byte
	_, e := f.ReadAt(b[:], 0)
	return e == nil && string(b[:4]) == "GGUF" && b[4] >= 1 && b[4] <= 3
}
func (m *Manager) job(t Task, run func(context.Context) error) Task {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel[t.Id] = cancel
	t.Status = "running"
	t.Error = ""
	m.Tasks[t.Id] = t
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer cancel()
		e := run(ctx)
		m.Lock()
		defer m.Unlock()
		delete(m.cancel, t.Id)
		x := m.Tasks[t.Id]
		switch {
		case x.Status == "canceling":
			x.Status = "canceled"
			os.Remove(filepath.Join(m.dir, "downloads", t.Id))
		case x.Status == "pausing":
			x.Status = "paused"
		case e != nil:
			x.Status = "failed"
			x.Error = t.Type + " failed"
			var reason taskError
			if errors.As(e, &reason) {
				x.Error = string(reason)
			} else if errors.Is(e, context.DeadlineExceeded) {
				x.Error = "timeout"
			} else if errors.Is(e, invalid) {
				x.Error = "invalid response or checksum"
			} else if errors.Is(e, missing) {
				x.Error = "release asset unavailable"
			} else if errors.Is(e, conflict) {
				x.Error = "process exited or failed health check"
			} else if _, ok := e.(*url.Error); ok {
				x.Error = "network request failed"
			}
		default:
			x.Status = "completed"
			x.Progress = 100
		}
		m.Tasks[t.Id] = x
		m.save()
	}()
	return t
}
func (m *Manager) download(t Task) (Task, error) {
	base := m.cfg.Sources[t.Source]
	u, e := url.Parse(base)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || !validRepo(t.Repo) || !gguf(t.File) {
		return t, invalid
	}
	if t.Sha256 != "" {
		if b, e := hex.DecodeString(t.Sha256); e != nil || len(b) != 32 {
			return t, invalid
		}
	}
	if _, e = os.Lstat(m.modelPath(t.File)); !os.IsNotExist(e) {
		return t, conflict
	}
	for id, x := range m.Tasks {
		if m.cancel[id] != nil && strings.EqualFold(x.File, t.File) {
			return t, conflict
		}
	}
	prefix := "/"
	if t.Source == "modelscope" {
		prefix = "/models/"
	}
	target := strings.TrimRight(base, "/") + prefix + t.Repo + "/resolve/main/" + t.File
	if t.Source == "modelscope" {
		target = strings.Replace(target, "/resolve/main/", "/resolve/master/", 1)
	}
	return m.job(t, func(ctx context.Context) error { return m.fetch(ctx, t, target) }), nil
}
func (m *Manager) fetch(ctx context.Context, t Task, target string) error {
	path := filepath.Join(m.dir, "downloads", t.Id)
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	offset, e := f.Seek(0, io.SeekEnd)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
	if e != nil {
		return e
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	client := http.Client{Timeout: 24 * time.Hour, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		host := r.URL.Hostname()
		if len(via) > 8 || r.URL.Scheme != "https" || !(host == via[0].URL.Hostname() || strings.HasSuffix(host, ".huggingface.co") || strings.HasSuffix(host, ".hf.co") || strings.HasSuffix(host, ".modelscope.cn") || strings.HasSuffix(host, ".aliyuncs.com")) {
			return invalid
		}
		return nil
	}}
	res, e := client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	var total int64
	switch res.StatusCode {
	case 200:
		if e = f.Truncate(0); e != nil {
			return e
		}
		if _, e = f.Seek(0, 0); e != nil {
			return e
		}
		offset = 0
		total = res.ContentLength
	case 206:
		var start, end int64
		if n, _ := fmt.Sscanf(res.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); n != 3 || start != offset || end != total-1 {
			return invalid
		}
	default:
		if res.StatusCode == 416 {
			f.Truncate(0)
		}
		return taskError(fmt.Sprintf("download HTTP %d", res.StatusCode))
	}
	buf := make([]byte, 256<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, e = f.Write(buf[:n]); e != nil {
				return e
			}
			offset += int64(n)
			m.Lock()
			x := m.Tasks[t.Id]
			x.Bytes = offset
			x.Total = total
			if total > 0 {
				x.Progress = int(offset * 100 / total)
			}
			m.Tasks[t.Id] = x
			m.Unlock()
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if total > 0 && offset != total || !magic(f) {
		return invalid
	}
	if t.Sha256 != "" {
		h := sha256.New()
		if _, e = f.Seek(0, 0); e != nil {
			return e
		}
		if _, e = io.Copy(h, f); e != nil || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), t.Sha256) {
			f.Truncate(0)
			return invalid
		}
	}
	if e = f.Close(); e != nil {
		return e
	}
	m.Lock()
	defer m.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dest := m.modelPath(t.File)
	if e = os.Link(path, dest); e != nil {
		return e
	}
	os.Remove(path)
	v, e := m.index(t.File, t.Catalog, t.Quant)
	if e == nil {
		x := m.Tasks[t.Id]
		x.ModelId = v.Id
		m.Tasks[t.Id] = x
	}
	return e
}
