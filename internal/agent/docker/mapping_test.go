package docker

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func loadInspect(t *testing.T) inspectJSON {
	t.Helper()
	data, err := os.ReadFile("testdata/inspect_web.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw inspectJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMapInspectNeverCarriesEnv(t *testing.T) {
	out, err := json.Marshal(mapInspect(loadInspect(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"hunter2", "DB_PASSWORD", "s3cr3t", "SECRET_KEY"} {
		if strings.Contains(string(out), leak) {
			t.Fatalf("mapped container leaks %q: %s", leak, out)
		}
	}
}

// The decode target itself must have no place to hold Env.
func TestInspectJSONNeverDecodesEnv(t *testing.T) {
	data, err := json.Marshal(loadInspect(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hunter2") || strings.Contains(string(data), "Env") {
		t.Fatalf("inspectJSON retained env data: %s", data)
	}
}

func TestMapInspectReadsComposeLabels(t *testing.T) {
	c := mapInspect(loadInspect(t))
	if c.Project != "afraz-prod" || c.Service != "web" {
		t.Fatalf("project/service = %q/%q", c.Project, c.Service)
	}
	if c.Name != "afraz-prod-web-1" {
		t.Fatalf("name = %q", c.Name)
	}
	if c.ID != "0123456789ab" {
		t.Fatalf("id = %q", c.ID)
	}
	if c.State != "running" || c.Health != "healthy" || c.RestartCount != 3 {
		t.Fatalf("state=%q health=%q restarts=%d", c.State, c.Health, c.RestartCount)
	}
	if c.StartedAt.IsZero() {
		t.Fatal("started_at not parsed")
	}
	if c.Revision != "0d8d039c982f5b6a7e1c2d3f4a5b6c7d8e9f0a1b" {
		t.Fatalf("revision = %q", c.Revision)
	}
}

func TestMapInspectWithoutHealthcheck(t *testing.T) {
	raw := loadInspect(t)
	raw.State.Health = nil
	if got := mapInspect(raw).Health; got != "" {
		t.Fatalf("health = %q", got)
	}
}

func TestRevisionFromImage(t *testing.T) {
	cases := map[string]string{
		"afraz:0d8d039c982f5b6a7e1c2d3f4a5b6c7d8e9f0a1b": "0d8d039c982f5b6a7e1c2d3f4a5b6c7d8e9f0a1b",
		"scholaratlas:abc1234":                           "abc1234",
		"redis:7-alpine":                                 "",
		"nginx":                                          "",
		"localhost:5000/app":                             "",
		"registry:5000/app:abc1234":                      "abc1234",
		"app:abc123":                                     "",
	}
	for image, want := range cases {
		if got := revisionFromImage(image); got != want {
			t.Errorf("revisionFromImage(%q) = %q, want %q", image, got, want)
		}
	}
}

func TestCPUPercent(t *testing.T) {
	var s statsJSON
	s.CPUStats.CPUUsage.TotalUsage = 1200
	s.PreCPUStats.CPUUsage.TotalUsage = 1000
	s.CPUStats.SystemCPUUsage = 11000
	s.PreCPUStats.SystemCPUUsage = 10000
	s.CPUStats.OnlineCPUs = 4
	if got := cpuPercent(s); got != 80.0 {
		t.Fatalf("cpuPercent = %v, want 80", got)
	}
	s.CPUStats.SystemCPUUsage = s.PreCPUStats.SystemCPUUsage
	if got := cpuPercent(s); got != 0 {
		t.Fatalf("zero system delta = %v, want 0", got)
	}
}

func TestStatsFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/stats_web.json")
	if err != nil {
		t.Fatal(err)
	}
	var s statsJSON
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if got := memBytes(s); got != 100000000 {
		t.Fatalf("memBytes = %d, want usage minus inactive_file", got)
	}
	if got := cpuPercent(s); got != 80.0 {
		t.Fatalf("fixture cpu = %v", got)
	}
}
