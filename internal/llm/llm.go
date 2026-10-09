package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"example.com/internal/config"
	"google.golang.org/genai"
)

type LLMService interface {
	Generate(ctx context.Context, prompt string) (string, error)
	GenerateEmbedding(ctx context.Context, text string) ([]float32, error)
}

func NewLLMService(cfg config.LLMConfig) (LLMService, error) {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	switch provider {
	case "gemini":
		if cfg.GeminiAPIKey == "" {
			return nil, fmt.Errorf("GEMINI_API_KEY is required when LLM_PROVIDER=gemini")
		}
		model := cfg.GeminiModel
		if model == "" {
			model = "gemini-2.5-pro"
		}
		return NewGeminiService(cfg.GeminiAPIKey, model, cfg.OllamaBaseURL, cfg.OllamaEmbedModel)
	case "ollama":
		fallthrough
	default:
		baseURL := cfg.OllamaBaseURL
		if baseURL == "" {
			baseURL = "http://localhost:11434"
		}
		model := cfg.OllamaModel
		if model == "" {
			model = "llama3.1"
		}
		fallbackModel := cfg.OllamaFallbackModel
		if fallbackModel == "" {
			fallbackModel = "llama3.2:1b"
		}
		embedModel := cfg.OllamaEmbedModel
		if embedModel == "" {
			embedModel = "all-minilm"
		}
		return NewOllamaService(baseURL, model, fallbackModel, embedModel), nil
	}
}

// ---- Ollama Provider ----

type ollamaService struct {
	baseURL       string
	model         string
	fallbackModel string
	embedModel    string
	client        *http.Client
}

func NewOllamaService(baseURL, model, fallbackModel, embedModel string) LLMService {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		ResponseHeaderTimeout: 300 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          10,
	}
	return &ollamaService{
		baseURL:       strings.TrimRight(baseURL, "/"),
		model:         model,
		fallbackModel: fallbackModel,
		embedModel:    embedModel,
		client: &http.Client{
			Timeout:   360 * time.Second,
			Transport: transport,
		},
	}
}

type ollamaGenerateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

type ollamaGenerateResponse struct {
	Response string `json:"response"`
	Error    string `json:"error,omitempty"`
}

func (s *ollamaService) doGenerate(ctx context.Context, modelName, prompt string) (string, error) {
	reqBody := ollamaGenerateRequest{
		Model:  modelName,
		Prompt: prompt,
		Stream: false,
	}

	data, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to encode ollama request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/api/generate", bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("failed to create ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama generate failed: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read ollama response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ollama error (status %d): %s", resp.StatusCode, string(bodyBytes))
	}

	var genResp ollamaGenerateResponse
	if err := json.Unmarshal(bodyBytes, &genResp); err != nil {
		return "", fmt.Errorf("failed to decode ollama response: %w", err)
	}

	if genResp.Error != "" {
		return "", fmt.Errorf("ollama generation error: %s", genResp.Error)
	}

	return strings.TrimSpace(genResp.Response), nil
}

func (s *ollamaService) Generate(ctx context.Context, prompt string) (string, error) {
	resp, err := s.doGenerate(ctx, s.model, prompt)
	if err == nil {
		return resp, nil
	}

	// Automated Model Cascading Fallback
	if s.fallbackModel != "" && s.fallbackModel != s.model {
		fmt.Printf("[Ollama Fallback] Primary model %s failed (%v); retrying with fallback model %s\n", s.model, err, s.fallbackModel)
		fallbackResp, fallbackErr := s.doGenerate(ctx, s.fallbackModel, prompt)
		if fallbackErr == nil {
			fmt.Printf("[Ollama Fallback] Fallback model %s succeeded\n", s.fallbackModel)
			return fallbackResp, nil
		}
		return "", fmt.Errorf("primary model %s failed (%v) and fallback model %s failed (%v)", s.model, err, s.fallbackModel, fallbackErr)
	}

	return "", err
}

type ollamaEmbedRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

type ollamaEmbedResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
	Error      string      `json:"error,omitempty"`
}

type ollamaLegacyEmbeddingRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type ollamaLegacyEmbeddingResponse struct {
	Embedding []float32 `json:"embedding"`
	Error     string    `json:"error,omitempty"`
}

func (s *ollamaService) GenerateEmbedding(ctx context.Context, text string) ([]float32, error) {
	embedReq := ollamaEmbedRequest{
		Model: s.embedModel,
		Input: text,
	}
	data, _ := json.Marshal(embedReq)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/api/embed", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to create embed request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var res ollamaEmbedResponse
			if err := json.NewDecoder(resp.Body).Decode(&res); err == nil && len(res.Embeddings) > 0 {
				return res.Embeddings[0], nil
			}
		}
		if resp.StatusCode != http.StatusNotFound {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("ollama embed error (%d): %s", resp.StatusCode, string(body))
		}
	} else {
		return nil, fmt.Errorf("ollama embed request failed: %w", err)
	}

	legacyReq := ollamaLegacyEmbeddingRequest{
		Model:  s.embedModel,
		Prompt: text,
	}
	data, _ = json.Marshal(legacyReq)
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/api/embeddings", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to create legacy embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err = s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama embedding request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama embedding failed (%d): %s", resp.StatusCode, string(b))
	}

	var legacyRes ollamaLegacyEmbeddingResponse
	if err := json.NewDecoder(resp.Body).Decode(&legacyRes); err != nil {
		return nil, fmt.Errorf("failed to decode legacy embedding: %w", err)
	}
	if len(legacyRes.Embedding) == 0 {
		return nil, fmt.Errorf("ollama returned empty embedding")
	}

	return legacyRes.Embedding, nil
}

// ---- Gemini Provider ----

type geminiService struct {
	client    *genai.Client
	model     string
	ollamaSvc LLMService
}

func NewGeminiService(apiKey, model, ollamaBaseURL, ollamaEmbedModel string) (LLMService, error) {
	ctx := context.Background()
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey: apiKey,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create gemini client: %w", err)
	}

	var ollamaSvc LLMService
	if ollamaBaseURL != "" && ollamaEmbedModel != "" {
		ollamaSvc = NewOllamaService(ollamaBaseURL, "", "", ollamaEmbedModel)
	}

	return &geminiService{
		client:    client,
		model:     model,
		ollamaSvc: ollamaSvc,
	}, nil
}

func (s *geminiService) Generate(ctx context.Context, prompt string) (string, error) {
	result, err := s.client.Models.GenerateContent(
		ctx,
		s.model,
		genai.Text(prompt),
		nil,
	)
	if err != nil {
		return "", fmt.Errorf("gemini generation failed: %w", err)
	}
	return strings.TrimSpace(result.Text()), nil
}

func (s *geminiService) GenerateEmbedding(ctx context.Context, text string) ([]float32, error) {
	if s.ollamaSvc != nil {
		emb, err := s.ollamaSvc.GenerateEmbedding(ctx, text)
		if err == nil {
			return emb, nil
		}
	}

	dim := int32(384)
	res, err := s.client.Models.EmbedContent(
		ctx,
		"text-embedding-004",
		genai.Text(text),
		&genai.EmbedContentConfig{
			OutputDimensionality: &dim,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("gemini embedding failed: %w", err)
	}
	if len(res.Embeddings) == 0 || len(res.Embeddings[0].Values) == 0 {
		return nil, fmt.Errorf("empty embedding returned from gemini")
	}
	return res.Embeddings[0].Values, nil
}
