package services

import (
	"strings"
	"testing"

	"example.com/internal/config"
)

func TestExtractiveFallbackAnalysis(t *testing.T) {
	chunk := TranscriptChunk{
		Start: 10.0,
		End:   120.0,
		Segments: []MergedSegment{
			{
				Speaker: "Alice",
				Text:    "Good morning everyone, let us review the quarterly release.",
				Start:   10.0,
				End:     25.0,
			},
			{
				Speaker: "Bob",
				Text:    "We agreed to migrate the database by next Tuesday.",
				Start:   26.0,
				End:     45.0,
			},
			{
				Speaker: "Charlie",
				Text:    "I will handle the Docker deployment and follow up with QA.",
				Start:   46.0,
				End:     70.0,
			},
		},
	}

	analysis := extractiveFallbackAnalysis(chunk)

	if analysis.Summary == "" {
		t.Errorf("expected non-empty summary")
	}

	if len(analysis.Decisions) != 1 {
		t.Errorf("expected 1 decision extracted, got %d", len(analysis.Decisions))
	} else if !strings.Contains(analysis.Decisions[0].Text, "agreed") {
		t.Errorf("expected decision to contain 'agreed', got '%s'", analysis.Decisions[0].Text)
	}

	if len(analysis.ActionItems) != 1 {
		t.Errorf("expected 1 action item extracted, got %d", len(analysis.ActionItems))
	} else if !strings.Contains(analysis.ActionItems[0].Task, "will handle") {
		t.Errorf("expected action item to contain 'will handle', got '%s'", analysis.ActionItems[0].Task)
	}
}

func TestResolveModelPathsAdaptive(t *testing.T) {
	svc := &transcribeService{
		cfg: config.TranscriptionConfig{
			Model:                    "large-v3-turbo",
			WhisperModelPath:         "whisper/whisper.cpp/models/ggml-large-v3-turbo-q5_0.bin",
			FallbackModel:            "base",
			FallbackModelPath:        "whisper/whisper.cpp/models/ggml-base.bin",
			AutoFastMode:             true,
			FastModeThresholdSeconds: 900.0,
		},
	}

	// 1. Short audio (300s <= 900s) -> should pick primary model (large-v3-turbo)
	primaryShort, fallbackShort, reasonShort := svc.resolveModelPaths("", 300.0)
	if !strings.Contains(primaryShort, "large-v3-turbo") {
		t.Errorf("expected primary model for short audio to be large-v3-turbo, got '%s'", primaryShort)
	}
	if reasonShort != "" {
		t.Errorf("expected no routing reason for short audio, got '%s'", reasonShort)
	}
	if !strings.Contains(fallbackShort, "base") {
		t.Errorf("expected fallback model to be base, got '%s'", fallbackShort)
	}

	// 2. Long audio (1500s > 900s) with AutoFastMode true -> should auto-route to fallback model (base)
	primaryLong, fallbackLong, reasonLong := svc.resolveModelPaths("", 1500.0)
	if !strings.Contains(primaryLong, "base") {
		t.Errorf("expected auto-routed primary model for long audio to be base, got '%s'", primaryLong)
	}
	if !strings.Contains(reasonLong, "exceeds threshold") {
		t.Errorf("expected routing reason mentioning exceeds threshold, got '%s'", reasonLong)
	}
	if !strings.Contains(fallbackLong, "base") {
		t.Errorf("expected fallback model to be base, got '%s'", fallbackLong)
	}
}
