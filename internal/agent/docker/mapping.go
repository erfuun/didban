package docker

import (
	"strings"
	"time"

	"didban/internal/agentapi"
)

const (
	labelComposeProject = "com.docker.compose.project"
	labelComposeService = "com.docker.compose.service"
	shortIDLen          = 12
)

// inspectJSON is the only shape `docker inspect` output is decoded into. It
// deliberately has no Config.Env (or any other secret-bearing) field: the
// production containers carry secrets in their environment, and a field that
// does not exist cannot be decoded, logged or sent to the hub by mistake.
type inspectJSON struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status    string    `json:"Status"`
		StartedAt time.Time `json:"StartedAt"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

// statsJSON is the subset of the stats response (stream=false, including the
// previous sample) needed for CPU and memory figures.
type statsJSON struct {
	CPUStats    cpuStatsJSON `json:"cpu_stats"`
	PreCPUStats cpuStatsJSON `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

type cpuStatsJSON struct {
	CPUUsage struct {
		TotalUsage  uint64   `json:"total_usage"`
		PercpuUsage []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	SystemCPUUsage uint64 `json:"system_cpu_usage"`
	OnlineCPUs     uint32 `json:"online_cpus"`
}

// mapInspect converts decoded inspect output to the wire type. CPU and memory
// are filled in later from the stats cache.
func mapInspect(raw inspectJSON) agentapi.Container {
	id := raw.ID
	if len(id) > shortIDLen {
		id = id[:shortIDLen]
	}
	c := agentapi.Container{
		ID:           id,
		Name:         strings.TrimPrefix(raw.Name, "/"),
		Project:      raw.Config.Labels[labelComposeProject],
		Service:      raw.Config.Labels[labelComposeService],
		Image:        raw.Config.Image,
		Revision:     revisionFromImage(raw.Config.Image),
		State:        raw.State.Status,
		StartedAt:    raw.State.StartedAt,
		RestartCount: raw.RestartCount,
	}
	if h := raw.State.Health; h != nil && h.Status != "none" {
		c.Health = h.Status
	}
	return c
}

// cpuPercent is the CPU usage between the two samples in s, as a percentage
// of one core per online CPU (so 100% per fully used core).
func cpuPercent(s statsJSON) float64 {
	if s.CPUStats.CPUUsage.TotalUsage < s.PreCPUStats.CPUUsage.TotalUsage ||
		s.CPUStats.SystemCPUUsage <= s.PreCPUStats.SystemCPUUsage {
		return 0
	}
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage - s.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(s.CPUStats.SystemCPUUsage - s.PreCPUStats.SystemCPUUsage)
	cpus := float64(s.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpus == 0 {
		cpus = 1
	}
	return cpuDelta / sysDelta * cpus * 100
}

// memBytes is memory usage without reclaimable page cache, matching what
// `docker stats` reports (inactive_file on cgroup v2, cache on v1).
func memBytes(s statsJSON) uint64 {
	cache := s.MemoryStats.Stats["inactive_file"]
	if cache == 0 {
		cache = s.MemoryStats.Stats["total_inactive_file"]
	}
	if cache == 0 {
		cache = s.MemoryStats.Stats["cache"]
	}
	if cache >= s.MemoryStats.Usage {
		return s.MemoryStats.Usage
	}
	return s.MemoryStats.Usage - cache
}

// revisionFromImage returns the image tag when it looks like a git revision
// (7-64 hex characters), else "".
func revisionFromImage(image string) string {
	if i := strings.IndexByte(image, '@'); i >= 0 {
		image = image[:i]
	}
	i := strings.LastIndexByte(image, ':')
	// A colon before the last slash is a registry port, not a tag separator.
	if i < 0 || strings.IndexByte(image[i:], '/') >= 0 {
		return ""
	}
	tag := image[i+1:]
	if len(tag) < 7 || len(tag) > 64 {
		return ""
	}
	for _, r := range tag {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return ""
		}
	}
	return tag
}
