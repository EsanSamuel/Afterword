package hardware

import (
	"context"
	"encoding/csv"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

type GPU struct {
	Name        string `json:"name"`
	TotalMiB    int    `json:"total_mib"`
	FreeMiB     int    `json:"free_mib"`
	Utilization int    `json:"utilization_percent"`
}

type Snapshot struct {
	OS           string   `json:"os"`
	CPU          string   `json:"cpu"`
	LogicalCPUs  int      `json:"logical_cpus"`
	CPUPercent   *float64 `json:"cpu_percent,omitempty"`
	RAMTotal     uint64   `json:"ram_total,omitempty"`
	RAMAvailable uint64   `json:"ram_available,omitempty"`
	DiskTotal    uint64   `json:"disk_total,omitempty"`
	DiskFree     uint64   `json:"disk_free,omitempty"`
	GPUs         []GPU    `json:"gpus"`
	GPUStatus    string   `json:"gpu_status"`
}

// Read samples hardware only when requested. NVIDIA detection is optional.
func Read(ctx context.Context) Snapshot {
	s := Snapshot{OS: runtime.GOOS, LogicalCPUs: runtime.NumCPU(), GPUs: []GPU{}, GPUStatus: "unavailable"}
	if info, err := cpu.InfoWithContext(ctx); err == nil && len(info) > 0 {
		s.CPU = info[0].ModelName
	}
	if usage, err := cpu.PercentWithContext(ctx, 150*time.Millisecond, false); err == nil && len(usage) > 0 {
		s.CPUPercent = &usage[0]
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		s.RAMTotal, s.RAMAvailable = m.Total, m.Available
	}
	if cwd, err := os.Getwd(); err == nil {
		if d, err := disk.UsageWithContext(ctx, cwd); err == nil {
			s.DiskTotal, s.DiskFree = d.Total, d.Free
		}
	}
	gpuCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(gpuCtx, "nvidia-smi", "--query-gpu=name,memory.total,memory.free,utilization.gpu", "--format=csv,noheader,nounits").Output()
	if err == nil {
		s.GPUStatus = "no NVIDIA GPU reported"
		rows, err := csv.NewReader(strings.NewReader(string(output))).ReadAll()
		if err == nil {
			for _, row := range rows {
				if len(row) != 4 {
					continue
				}
				total, e1 := strconv.Atoi(strings.TrimSpace(row[1]))
				free, e2 := strconv.Atoi(strings.TrimSpace(row[2]))
				util, e3 := strconv.Atoi(strings.TrimSpace(row[3]))
				if e1 != nil || e2 != nil || e3 != nil {
					continue
				}
				s.GPUs = append(s.GPUs, GPU{strings.TrimSpace(row[0]), total, free, util})
			}
			if len(s.GPUs) > 0 {
				s.GPUStatus = "available"
			}
		}
	}
	return s
}
