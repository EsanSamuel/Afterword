package modelsettings

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"example.com/internal/llm"
)

type fakeModels struct{}

func (fakeModels) List(context.Context) ([]llm.LocalModel, error) { return nil, nil }
func (fakeModels) Info(_ context.Context, name string) (llm.ModelInfo, error) {
	if name == "missing" {
		return llm.ModelInfo{}, fmt.Errorf("missing")
	}
	if name == "embed" {
		return llm.ModelInfo{Capabilities: []string{"embedding"}}, nil
	}
	return llm.ModelInfo{Capabilities: []string{"completion"}}, nil
}
func (fakeModels) Pull(ctx context.Context, _ string, _ func(llm.PullProgress)) error {
	<-ctx.Done()
	return ctx.Err()
}
func (fakeModels) Delete(context.Context, string) error { return nil }

func TestManagerPreferencesAndCancel(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "models.json"))
	manager := NewManager(fakeModels{}, store)
	if err := manager.SavePreferences(context.Background(), Preferences{Generation: "embed", RAG: "chat"}); err == nil {
		t.Fatal("expected capability error")
	}
	if err := manager.SavePreferences(context.Background(), Preferences{Generation: "missing", RAG: "chat"}); err == nil {
		t.Fatal("expected unavailable model error")
	}
	if err := manager.SavePreferences(context.Background(), Preferences{Generation: "chat", RAG: "chat"}); err != nil {
		t.Fatal(err)
	}
	job := manager.StartPull("download")
	if !manager.Cancel(job.ID) {
		t.Fatal("job not found")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		current, _ := manager.Job(job.ID)
		if current.State == "cancelled" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("download did not cancel")
}
