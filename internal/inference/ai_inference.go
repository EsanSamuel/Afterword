package inference

import (
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

type WhisperInferenceResult struct {
	CPU            float64
	RAM            uint64
	InferenceTime  float64
	RealTimeFactor float64
	AudioDuration  float64
}

func CollectWhisperMetrics(
	pid int,
	elapsed time.Duration,
	audioDuration float64,
) (WhisperInferenceResult, error) {
	transcriptionTime := elapsed.Seconds()
	rtf := 0.0
	if audioDuration > 0 {
		rtf = transcriptionTime / audioDuration
	}

	var cpu float64
	var ram uint64

	if pid > 0 {
		if p, err := process.NewProcess(int32(pid)); err == nil {
			if c, err := p.CPUPercent(); err == nil {
				cpu = c
			}
			if m, err := p.MemoryInfo(); err == nil && m != nil {
				ram = m.RSS
			}
		}
	}

	return WhisperInferenceResult{
		CPU:            cpu,
		RAM:            ram,
		InferenceTime:  transcriptionTime,
		RealTimeFactor: rtf,
		AudioDuration:  audioDuration,
	}, nil
}
