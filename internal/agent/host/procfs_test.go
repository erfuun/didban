package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func fakeStatfs(path string) (uint64, uint64, error) { return 100, 40, nil }

func TestReadParsesLoadAndMemory(t *testing.T) {
	r := &Reader{Root: "testdata/proc1", Statfs: fakeStatfs}
	s, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if s.Load1 != 0.52 || s.Load5 != 0.48 || s.Load15 != 0.40 {
		t.Errorf("load = %v %v %v", s.Load1, s.Load5, s.Load15)
	}
	if s.NumCPU != 32 {
		t.Errorf("NumCPU = %d, want 32", s.NumCPU)
	}
	if s.MemTotal != 65_000_000*1024 || s.MemAvailable != 40_000_000*1024 {
		t.Errorf("mem = %d / %d", s.MemTotal, s.MemAvailable)
	}
	if s.SwapTotal != 8_000_000*1024 || s.SwapFree != 7_500_000*1024 {
		t.Errorf("swap = %d / %d", s.SwapTotal, s.SwapFree)
	}
	if s.UptimeSec != 123456 {
		t.Errorf("uptime = %d", s.UptimeSec)
	}
	if s.CPUPercent != 0 {
		t.Errorf("first CPUPercent = %v, want 0", s.CPUPercent)
	}
}

func TestCPUPercentFromDelta(t *testing.T) {
	r := &Reader{Root: "testdata/proc1", Statfs: fakeStatfs}
	if _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	r.Root = "testdata/proc2"
	s, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if s.CPUPercent < 29.999 || s.CPUPercent > 30.001 {
		t.Errorf("CPUPercent = %v, want 30", s.CPUPercent)
	}
}

func TestDisksFilterPseudoFS(t *testing.T) {
	r := &Reader{Root: "testdata/proc1", Statfs: fakeStatfs}
	s, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Disks) != 2 || s.Disks[0].Mount != "/" || s.Disks[1].Mount != "/boot/efi" {
		t.Fatalf("disks = %+v", s.Disks)
	}
	if s.Disks[0].Total != 100 || s.Disks[0].Used != 60 {
		t.Errorf("disk = %+v", s.Disks[0])
	}
}

func TestDisksSkipFailedStatfs(t *testing.T) {
	r := &Reader{Root: "testdata/proc1", Statfs: func(string) (uint64, uint64, error) {
		return 0, 0, errors.New("boom")
	}}
	s, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Disks) != 0 {
		t.Errorf("disks = %+v, want none", s.Disks)
	}
}

func TestNetExcludesVirtualInterfaces(t *testing.T) {
	r := &Reader{Root: "testdata/proc1", Statfs: fakeStatfs}
	s, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if s.NetRxBytes != 1_200_000 || s.NetTxBytes != 600_000 {
		t.Errorf("net = rx %d tx %d", s.NetRxBytes, s.NetTxBytes)
	}
}

func TestReadFailsWhenMountsMissing(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"stat", "loadavg", "meminfo", "uptime"} {
		b, err := os.ReadFile(filepath.Join("testdata/proc1", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "net"), 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile("testdata/proc1/net/dev")
	if err := os.WriteFile(filepath.Join(root, "net", "dev"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Reader{Root: root, Statfs: fakeStatfs}
	if _, err := r.Read(); err == nil {
		t.Fatal("Read() succeeded without a mounts file")
	}
}
