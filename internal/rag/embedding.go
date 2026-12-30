package rag

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"sync"
	"time"
)

// Embedder is implemented by the existing LLM service.
type Embedder interface {
	GenerateEmbedding(context.Context, string) ([]float32, error)
}

// EmbeddingService validates dimensions and caches results for one model instance.
// Create a new service when changing the model.
type EmbeddingService struct {
	model      Embedder
	dimensions int
	attempts   int
	delay      time.Duration
	mu         sync.Mutex
	cache      map[[32]byte][]float32
}

func NewEmbeddingService(model Embedder, dimensions, attempts int, delay time.Duration) (*EmbeddingService, error) {
	if model == nil || dimensions <= 0 || attempts <= 0 || delay < 0 {
		return nil, fmt.Errorf("invalid embedding configuration")
	}
	return &EmbeddingService{model: model, dimensions: dimensions, attempts: attempts, delay: delay, cache: make(map[[32]byte][]float32)}, nil
}

func (s *EmbeddingService) Embed(ctx context.Context, text string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(text))
	s.mu.Lock()
	cached, ok := s.cache[key]
	if ok {
		cached = append([]float32(nil), cached...)
	}
	s.mu.Unlock()
	if ok {
		return cached, nil
	}
	var last error
	for attempt := 0; attempt < s.attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vector, err := s.model.GenerateEmbedding(ctx, text)
		if err == nil && len(vector) != s.dimensions {
			err = fmt.Errorf("embedding dimension %d, expected %d", len(vector), s.dimensions)
		}
		if err == nil {
			var norm float64
			for _, value := range vector {
				f := float64(value)
				if math.IsNaN(f) || math.IsInf(f, 0) {
					err = fmt.Errorf("embedding contains non-finite values")
					break
				}
				norm += f * f
			}
			if err == nil && norm == 0 {
				err = fmt.Errorf("embedding has zero norm")
			}
		}
		if err == nil {
			s.mu.Lock()
			if len(s.cache) >= 256 {
				clear(s.cache)
			}
			s.cache[key] = append([]float32(nil), vector...)
			s.mu.Unlock()
			return vector, nil
		}
		last = err
		if attempt+1 < s.attempts {
			timer := time.NewTimer(s.delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil, fmt.Errorf("generate embedding: %w", last)
}
