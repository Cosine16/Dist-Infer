package manager

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/profiles"
	_ "modernc.org/sqlite"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

type Config struct {
	DeviceKind  string            `json:"deviceKind,omitempty"`
	Id          string            `json:"id"`
	Listen      string            `json:"listen"`
	Server      string            `json:"server"`
	AllowHTTP   bool              `json:"allowHTTP"`
	Certificate string            `json:"certificate"`
	Key         string            `json:"key"`
	LlamaServer string            `json:"llamaServer"`
	Llmfit      string            `json:"llmfit"`
	FitPort     int               `json:"fitPort"`
	Bind        string            `json:"bind"`
	Sources     map[string]string `json:"sources"`
}

type Model struct {
	Id      string `json:"id"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
	Catalog string `json:"catalog"`
	Quant   string `json:"quant"`
}

type Instance struct {
	Id          string            `json:"id"`
	ProfileId   string            `json:"profileId"`
	Port        int               `json:"port"`
	PublicModel string            `json:"publicModel"`
	Schedulable bool              `json:"schedulable"`
	AutoStart   bool              `json:"autoStart"`
	Desired     bool              `json:"desired"`
	Status      string            `json:"status"`
	Logs        []string          `json:"logs"`
	Active      *profiles.Profile `json:"active"`
}

type Task struct {
	Id         string `json:"id"`
	Type       string `json:"type"`
	Status     string `json:"status"`
	Progress   int    `json:"progress"`
	Bytes      int64  `json:"bytes"`
	Total      int64  `json:"total"`
	Error      string `json:"error"`
	Source     string `json:"source"`
	Repo       string `json:"repo"`
	File       string `json:"file"`
	Catalog    string `json:"catalog"`
	Quant      string `json:"quant"`
	ModelId    string `json:"modelId"`
	InstanceId string `json:"instanceId"`
	Sha256     string `json:"sha256"`
}

type State struct {
	Models    map[string]Model            `json:"models"`
	Profiles  map[string]profiles.Profile `json:"profiles"`
	Instances map[string]Instance         `json:"instances"`
	Tasks     map[string]Task             `json:"tasks"`
}

type Manager struct {
	sync.Mutex
	State
	cfg       Config
	dir       string
	db        *sql.DB
	ctx       context.Context
	cancel    map[string]context.CancelFunc
	processes map[string]*exec.Cmd
	wake      chan struct{}
	syncMu    sync.Mutex
	joined    bool
	done      map[string]chan struct{}
	workers   sync.WaitGroup
}

func ID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func Init(dir string) (Config, error) {
	var c Config
	for _, p := range []string{"bin", "models", "downloads", "logs"} {
		if e := os.MkdirAll(filepath.Join(dir, p), 0700); e != nil {
			return c, e
		}
	}
	b, e := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(e, os.ErrNotExist) {
		c = Config{Id: ID(), Listen: "127.0.0.1:9000", Bind: "127.0.0.1", FitPort: 8787, Sources: map[string]string{"hf": "https://huggingface.co", "modelscope": "https://modelscope.cn"}}
		e = Save(dir, c)
	} else if e == nil {
		e = json.Unmarshal(b, &c)
	}
	return c, e
}
func Save(dir string, c Config) error {
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	path := filepath.Join(dir, "config.json")
	if e = os.WriteFile(path+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(path+".tmp", path)
}
func Open(ctx context.Context, dir string, c Config) (*Manager, error) {
	db, e := sql.Open("sqlite", filepath.Join(dir, "manager.db"))
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	m := &Manager{ctx: ctx, cfg: c, dir: dir, db: db, wake: make(chan struct{}, 1), done: map[string]chan struct{}{}, processes: map[string]*exec.Cmd{}, cancel: map[string]context.CancelFunc{}}
	m.State = State{map[string]Model{}, map[string]profiles.Profile{}, map[string]Instance{}, map[string]Task{}}
	_, e = db.Exec("CREATE TABLE IF NOT EXISTS snapshot (id INTEGER PRIMARY KEY, data BLOB NOT NULL)")
	if e == nil {
		var b []byte
		e = db.QueryRow("SELECT data FROM snapshot WHERE id=1").Scan(&b)
		if e == sql.ErrNoRows {
			e = nil
		} else if e == nil {
			e = json.Unmarshal(b, &m.State)
		}
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	for id, t := range m.Tasks {
		if t.Status == "running" || t.Status == "queued" || t.Status == "pausing" || t.Status == "canceling" {
			t.Status = "failed"
			t.Error = "interrupted"
			m.Tasks[id] = t
		}
	}
	for id, i := range m.Instances {
		i.Status = "stopped"
		i.Active = nil
		m.Instances[id] = i
	}
	return m, nil
}
func (m *Manager) save() error {
	b, e := json.Marshal(m.State)
	if e == nil {
		_, e = m.db.Exec("INSERT OR REPLACE INTO snapshot VALUES(1,?)", b)
	}
	return e
}
func (m *Manager) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *Manager) transition(i Instance, status string) {
	i.Status = status
	i.Logs = append(i.Logs[:len(i.Logs):len(i.Logs)], time.Now().UTC().Format(time.RFC3339)+" "+status)
	if len(i.Logs) > 50 {
		i.Logs = i.Logs[len(i.Logs)-50:]
	}
	m.Instances[i.Id] = i
	m.notify()
}
func (m *Manager) Start() {
	m.Lock()
	defer m.Unlock()
	m.workers.Add(2)
	go func() { defer m.workers.Done(); m.cluster() }()
	go func() { defer m.workers.Done(); m.serveFit() }()
	for _, i := range m.Instances {
		if i.AutoStart && i.Desired {
			m.action(i, "start", true)
		}
	}
}
func (m *Manager) Close() { m.workers.Wait(); m.db.Close() }
