package manager

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

var local = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func exchange(ctx context.Context, method, target, token string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if e := json.NewEncoder(&buf).Encode(body); e != nil {
			return e
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, target, &buf)
	if e != nil {
		return e
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := local.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("upstream %d", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out)
}
func (m *Manager) fit() string { return fmt.Sprintf("http://127.0.0.1:%d/api/v1/", m.cfg.FitPort) }
func childEnv() []string {
	var env []string
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		switch strings.ToUpper(key) {
		case "MANAGER_TOKEN", "CLUSTER_ADMIN_TOKEN", "CLUSTER_JOIN_TOKEN", "LLMFIT_MODELS_DIR":
			continue
		}
		env = append(env, pair)
	}
	return env
}
func (m *Manager) serveFit() {
	for m.ctx.Err() == nil {
		if exchange(m.ctx, "GET", m.fit()+"system", "", nil, &map[string]any{}) != nil {
			cmd := exec.CommandContext(m.ctx, m.binary("llmfit"), "serve", "--host", "127.0.0.1", "--port", strconv.Itoa(m.cfg.FitPort))
			cmd.Env = append(childEnv(), "LLMFIT_MODELS_DIR="+m.modelPath(""))
			cmd.Run()
		}
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(4 * time.Second):
		}
	}
}

type entry struct {
	Name    string `json:"name"`
	Sources []struct {
		Repo string `json:"repo"`
	} `json:"gguf_sources"`
}

func (m *Manager) catalog(r *http.Request) (any, error) {
	q := r.URL.Query()
	route := "models"
	method := "GET"
	var body any
	var name string
	switch r.URL.Path {
	case "/api/v1/system":
		route = "system"
		q = url.Values{}
	case "/api/v1/catalog/estimate", "/api/v1/catalog/concurrency":
		var values map[string]any
		if decode(r, &values) != nil {
			return nil, invalid
		}
		q = url.Values{}
		if strings.HasSuffix(r.URL.Path, "estimate") {
			route = "plan"
			method = "POST"
			body = values
		} else {
			route = "concurrency"
			for k, v := range values {
				q.Set(k, fmt.Sprint(v))
			}
		}
	default:
		if id := r.PathValue("id"); id != "" {
			b, e := base64.RawURLEncoding.DecodeString(id)
			if e != nil || len(b) == 0 {
				return nil, invalid
			}
			name = string(b)
			q.Set("search", name)
		}
		if strings.HasSuffix(r.URL.Path, "/recommendations") {
			route = "models/top"
		} else {
			q.Set("include_too_tight", "true")
		}
		q.Set("force_runtime", "llamacpp")
		if !q.Has("limit") {
			q.Set("limit", "100")
		}
	}
	var result map[string]any
	if e := exchange(r.Context(), method, m.fit()+route+"?"+q.Encode(), "", body, &result); e != nil {
		return nil, e
	}
	if rows, ok := result["models"].([]any); ok {
		for _, row := range rows {
			obj, ok := row.(map[string]any)
			if !ok {
				continue
			}
			n, _ := obj["name"].(string)
			obj["id"] = base64.RawURLEncoding.EncodeToString([]byte(n))
			if n == name && n != "" {
				if strings.HasSuffix(r.URL.Path, "/variants") {
					var v entry
					b, _ := json.Marshal(obj)
					json.Unmarshal(b, &v)
					repo := r.URL.Query().Get("repo")
					if repo == "" && len(v.Sources) > 0 {
						repo = v.Sources[0].Repo
					}
					if repo == "" {
						repo = n
					}
					if !validRepo(repo) {
						return nil, invalid
					}
					var info struct{ Siblings []struct{ Rfilename string } }
					if e := exchange(r.Context(), "GET", m.cfg.Sources["hf"]+"/api/models/"+repo, "", nil, &info); e != nil {
						return nil, e
					}
					files := []string{}
					for _, f := range info.Siblings {
						if gguf(f.Rfilename) {
							files = append(files, f.Rfilename)
						}
					}
					return map[string]any{"repo": repo, "files": files}, nil
				}
				return obj, nil
			}
		}
	}
	if name != "" {
		return nil, missing
	}
	return result, nil
}
