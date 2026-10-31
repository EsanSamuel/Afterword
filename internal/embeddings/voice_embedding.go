package embeddings

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type VoiceEmbedding struct {
	Model      string    `json:"model"`
	Dimensions int       `json:"dimensions"`
	Embedding  []float32 `json:"embedding"`
}

func findPython() (string, []string, error) {
	candidates := []struct {
		name string
		args []string
	}{
		{name: "python"},
		{name: "python3"},
		{name: "py", args: []string{"-3.12"}},
	}

	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate.name)
		if err == nil {
			return path, candidate.args, nil
		}
	}

	return "", nil, fmt.Errorf("Python executable not found")
}

func RunVoiceEmbedding(
	voiceAudioPath string,
	outputDir string,
) (VoiceEmbedding, error) {
	pythonCmd, pythonArgs, err := findPython()
	if err != nil {
		return VoiceEmbedding{}, err
	}

	audioPath, err := filepath.Abs(voiceAudioPath)
	if err != nil {
		return VoiceEmbedding{}, fmt.Errorf("resolve audio path: %w", err)
	}

	if _, err := os.Stat(audioPath); err != nil {
		return VoiceEmbedding{}, fmt.Errorf("audio file not found: %w", err)
	}

	scriptPath, err := filepath.Abs(
		filepath.Join("python", "extract_voice_embedding.py"),
	)
	if err != nil {
		return VoiceEmbedding{}, fmt.Errorf("resolve Python script path: %w", err)
	}

	if _, err := os.Stat(scriptPath); err != nil {
		return VoiceEmbedding{}, fmt.Errorf("Python script not found: %w", err)
	}

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return VoiceEmbedding{}, fmt.Errorf("create output directory: %w", err)
	}

	baseName := strings.TrimSuffix(
		filepath.Base(audioPath),
		filepath.Ext(audioPath),
	)

	embeddingFilePath := filepath.Join(outputDir, baseName+".json")

	args := append([]string{}, pythonArgs...)
	args = append(args, scriptPath, audioPath, embeddingFilePath)

	cmd := exec.Command(pythonCmd, args...)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return VoiceEmbedding{}, fmt.Errorf(
			"Python embedding extraction failed: %w\n%s",
			err,
			string(output),
		)
	}

	data, err := os.ReadFile(embeddingFilePath)
	if err != nil {
		return VoiceEmbedding{}, fmt.Errorf("read embedding file: %w", err)
	}

	var embedding VoiceEmbedding
	if err := json.Unmarshal(data, &embedding); err != nil {
		return VoiceEmbedding{}, fmt.Errorf(
			"decode embedding JSON: %w",
			err,
		)
	}

	if embedding.Dimensions <= 0 ||
		len(embedding.Embedding) != embedding.Dimensions {
		return VoiceEmbedding{}, fmt.Errorf(
			"invalid embedding: expected %d values, got %d",
			embedding.Dimensions,
			len(embedding.Embedding),
		)
	}

	return embedding, nil
}
