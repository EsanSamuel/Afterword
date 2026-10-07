package diarization

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
)

type Segment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker string  `json:"speaker"`
}

func findPythonScriptPath() (string, error) {
	candidates := []string{"python", "python3", "py"}
	for _, cmd := range candidates {
		path, err := exec.LookPath(cmd)
		if err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("python script not found")
}

func RunDiarization(audioPath string) ([]Segment, error) {
	hfToken := os.Getenv("HF_TOKEN")
	if hfToken == "" {
		return []Segment{
			{Start: 0, End: 999999, Speaker: "SPEAKER_00"},
		}, nil
	}

	pythonCmd, err := findPythonScriptPath()
	if err != nil {
		return []Segment{
			{Start: 0, End: 999999, Speaker: "SPEAKER_00"},
		}, nil
	}

	cmd := exec.Command(pythonCmd, "python/diarize.py", audioPath, hfToken)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		fmt.Printf("Diarization warning: %v (stderr: %s). Falling back to single speaker.\n", err, stderr.String())
		return []Segment{
			{Start: 0, End: 999999, Speaker: "SPEAKER_00"},
		}, nil
	}

	var diarizedSegments []Segment
	if err := json.Unmarshal(out, &diarizedSegments); err != nil {
		return nil, fmt.Errorf("failed to unmarshal diarized segments: %v", err)
	}
	return diarizedSegments, nil
}
