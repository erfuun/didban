//go:build integration

package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestLogsAgainstRealDocker(t *testing.T) {
	src, err := New()
	if err != nil {
		t.Fatal(err)
	}
	name := "didban-it-" + time.Now().Format("150405")
	out, err := exec.Command("docker", "run", "-d", "--name", name, "alpine",
		"sh", "-c", "echo hello; sleep 1").CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v: %s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	lines, errs := src.Logs(ctx, name, time.Time{}, false)
	var found bool
	for l := range lines {
		if strings.TrimSpace(l.Text) == "hello" && l.Stream == "stdout" && !l.Time.IsZero() {
			found = true
		}
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("no stdout line hello with a timestamp")
	}

	cs, err := src.Containers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, c := range cs {
		if c.Name == name {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("container %s missing from Containers()", name)
	}
}

func TestStatsAgainstRealDocker(t *testing.T) {
	src, err := New()
	if err != nil {
		t.Fatal(err)
	}
	name := "didban-it-stats-" + time.Now().Format("150405")
	if out, err := exec.Command("docker", "run", "-d", "--name", name, "alpine", "sleep", "30").CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v: %s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go src.RunStats(ctx, time.Hour)
	for ctx.Err() == nil {
		cs, err := src.Containers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cs {
			if c.Name == name && !c.StatsAt.IsZero() {
				if c.MemLimit == 0 {
					t.Fatalf("no memory limit in stats: %+v", c)
				}
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("stats were never sampled")
}
