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

func RunDiarization(audioPath string) ([]Segment, error) {
	hfToken := os.Getenv("HF_TOKEN")
	if hfToken == "" {
		return []Segment{
			{Start: 0, End: 999999, Speaker: "SPEAKER_00"},
		}, nil
	}

	pythonCmd := "python3"
	if _, err := exec.LookPath("python3"); err != nil {
		if _, err := exec.LookPath("py"); err == nil {
			pythonCmd = "py"
		} else if _, err := exec.LookPath("python"); err == nil {
			pythonCmd = "python"
		}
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
