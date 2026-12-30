package modelsettings

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"example.com/internal/llm"
	"github.com/google/uuid"
)

type Models interface {
	List(context.Context) ([]llm.LocalModel, error)
	Info(context.Context, string) (llm.ModelInfo, error)
	Pull(context.Context, string, func(llm.PullProgress)) error
	Delete(context.Context, string) error
}

type PullJob struct {
	ID       string           `json:"id"`
	Model    string           `json:"model"`
	State    string           `json:"state"`
	Progress llm.PullProgress `json:"progress"`
	Error    string           `json:"error,omitempty"`
	cancel   context.CancelFunc
}

type Manager struct {
	Models Models
	Store  *Store
	mu     sync.Mutex
	jobs   map[string]*PullJob
}

func NewManager(models Models, store *Store) *Manager {
	return &Manager{Models: models, Store: store, jobs: make(map[string]*PullJob)}
}

func (m *Manager) StartPull(name string) PullJob {
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	job := &PullJob{ID: uuid.NewString(), Model: name, State: "running", cancel: cancel}
	m.mu.Lock()
	if len(m.jobs) >= 100 {
		for id, old := range m.jobs {
			if old.State != "running" {
				delete(m.jobs, id)
			}
		}
	}
	m.jobs[job.ID] = job
	result := *job
	m.mu.Unlock()
	go func() {
		defer cancel()
		err := m.Models.Pull(ctx, name, func(p llm.PullProgress) { m.mu.Lock(); job.Progress = p; m.mu.Unlock() })
		m.mu.Lock()
		defer m.mu.Unlock()
		switch {
		case ctx.Err() != nil:
			job.State = "cancelled"
		case err != nil:
			job.State = "failed"
			job.Error = err.Error()
		default:
			job.State = "completed"
		}
	}()
	return result
}

func (m *Manager) Job(id string) (PullJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	if !ok {
		return PullJob{}, false
	}
	return *job, true
}

func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	if !ok {
		return false
	}
	if job.State == "running" {
		job.cancel()
	}
	return true
}

func (m *Manager) SavePreferences(ctx context.Context, p Preferences) error {
	for _, name := range []string{p.Generation, p.RAG} {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("generation and RAG models are required")
		}
		info, err := m.Models.Info(ctx, name)
		if err != nil {
			return fmt.Errorf("model %s is unavailable", name)
		}
		supported := false
		for _, capability := range info.Capabilities {
			if capability == "completion" {
				supported = true
			}
		}
		if !supported {
			return fmt.Errorf("model %s does not report completion capability", name)
		}
	}
	return m.Store.Save(p)
}
