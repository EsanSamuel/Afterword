package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// OllamaModels reuses the application's Ollama HTTP client.
type OllamaModels struct{ service *ollamaService }

func NewOllamaModels(baseURL string) *OllamaModels {
	return &OllamaModels{service: NewOllamaService(baseURL, "", "", "").(*ollamaService)}
}

type LocalModel struct {
	Name       string         `json:"name"`
	Size       int64          `json:"size"`
	ModifiedAt string         `json:"modified_at"`
	Details    map[string]any `json:"details"`
}

type ModelInfo struct {
	Capabilities []string       `json:"capabilities"`
	Details      map[string]any `json:"details"`
	ModelInfo    map[string]any `json:"model_info"`
}

type PullProgress struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (m *OllamaModels) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.service.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := m.service.client
	if path == "/api/pull" {
		streamClient := *client
		streamClient.Timeout = 0
		client = &streamClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Ollama request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("Ollama returned status %d", resp.StatusCode)
	}
	return resp, nil
}

func (m *OllamaModels) List(ctx context.Context) ([]LocalModel, error) {
	resp, err := m.request(ctx, http.MethodGet, "/api/tags", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result struct {
		Models []LocalModel `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if result.Models == nil {
		result.Models = []LocalModel{}
	}
	return result.Models, nil
}

func (m *OllamaModels) Info(ctx context.Context, name string) (ModelInfo, error) {
	resp, err := m.request(ctx, http.MethodPost, "/api/show", map[string]string{"model": name})
	if err != nil {
		return ModelInfo{}, err
	}
	defer resp.Body.Close()
	var result ModelInfo
	err = json.NewDecoder(resp.Body).Decode(&result)
	return result, err
}

func (m *OllamaModels) Pull(ctx context.Context, name string, update func(PullProgress)) error {
	resp, err := m.request(ctx, http.MethodPost, "/api/pull", map[string]any{"model": name, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(resp.Body)
	for {
		var progress PullProgress
		if err := decoder.Decode(&progress); err != nil {
			if err == io.EOF {
				return fmt.Errorf("Ollama pull ended before success")
			}
			return err
		}
		if progress.Error != "" {
			return fmt.Errorf("Ollama pull failed: %s", progress.Error)
		}
		update(progress)
		if progress.Status == "success" {
			return nil
		}
	}
}

func (m *OllamaModels) Delete(ctx context.Context, name string) error {
	resp, err := m.request(ctx, http.MethodDelete, "/api/delete", map[string]string{"model": name})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}
