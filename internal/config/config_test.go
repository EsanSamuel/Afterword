package config

import (
	"os"
	"testing"
)

func TestConfigFallbacks(t *testing.T) {
	os.Setenv("WHISPER_AUTO_FAST_MODE", "true")
	os.Setenv("WHISPER_FAST_MODE_THRESHOLD_SECONDS", "600")
	os.Setenv("WHISPER_FALLBACK_MODEL", "base")
	os.Setenv("WHISPER_FALLBACK_MODEL_PATH", "/app/models/ggml-base.bin")
	os.Setenv("OLLAMA_FALLBACK_MODEL", "llama3.2:1b")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected error loading config: %v", err)
	}

	if !cfg.Transcription.AutoFastMode {
		t.Errorf("expected AutoFastMode to be true")
	}
	if cfg.Transcription.FastModeThresholdSeconds != 600.0 {
		t.Errorf("expected FastModeThresholdSeconds 600.0, got %f", cfg.Transcription.FastModeThresholdSeconds)
	}
	if cfg.Transcription.FallbackModel != "base" {
		t.Errorf("expected FallbackModel 'base', got '%s'", cfg.Transcription.FallbackModel)
	}
	if cfg.Transcription.FallbackModelPath != "/app/models/ggml-base.bin" {
		t.Errorf("expected FallbackModelPath '/app/models/ggml-base.bin', got '%s'", cfg.Transcription.FallbackModelPath)
	}
	if cfg.LLM.OllamaFallbackModel != "llama3.2:1b" {
		t.Errorf("expected OllamaFallbackModel 'llama3.2:1b', got '%s'", cfg.LLM.OllamaFallbackModel)
	}
}
