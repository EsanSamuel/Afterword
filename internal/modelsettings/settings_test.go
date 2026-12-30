package modelsettings

import (
	"path/filepath"
	"testing"
)

func TestPreferencesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := NewStore(path)
	empty, err := store.Load()
	if err != nil || empty != (Preferences{}) {
		t.Fatalf("empty=%v err=%v", empty, err)
	}
	want := Preferences{Generation: "model-a", RAG: "model-b"}
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(path).Load()
	if err != nil || got != want {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
