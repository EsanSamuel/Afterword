package rag

import (
	"context"
	"errors"
	"testing"
)

type testEmbedder struct {
	calls     int
	vector    []float32
	failFirst bool
}

func (e *testEmbedder) GenerateEmbedding(context.Context, string) ([]float32, error) {
	e.calls++
	if e.failFirst && e.calls == 1 {
		return nil, errors.New("temporarily unavailable")
	}
	return e.vector, nil
}

func TestEmbeddingRetryCacheAndDimensions(t *testing.T) {
	model := &testEmbedder{vector: []float32{1, 2}, failFirst: true}
	service, err := NewEmbeddingService(model, 2, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	vector, err := service.Embed(context.Background(), "meeting")
	if err != nil || model.calls != 2 {
		t.Fatalf("calls=%d err=%v", model.calls, err)
	}
	vector[0] = 9
	cached, err := service.Embed(context.Background(), "meeting")
	if err != nil || cached[0] != 1 || model.calls != 2 {
		t.Fatalf("cached=%v calls=%d err=%v", cached, model.calls, err)
	}
	model.vector = []float32{1}
	if _, err := service.Embed(context.Background(), "other"); err == nil {
		t.Fatal("expected dimension error")
	}
}
