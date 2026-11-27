// Package host reads host-level resource figures from procfs.
package host

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"didban/internal/agentapi"
)

// Reader reads host stats from a procfs tree rooted at Root ("/proc" in
// production, a fixture directory in tests). It is not safe for concurrent use.
type Reader struct {
	Root string
	// Statfs returns the total and available bytes of the filesystem at path.
	Statfs func(path string) (total, free uint64, err error)

	prevTotal, prevIdle uint64
	havePrev            bool
}

var realFS = map[string]bool{"ext4": true, "xfs": true, "btrfs": true, "zfs": true, "vfat": true}

// Read returns current host stats. CPUPercent is 0 on the first call because
// it needs two samples to form a delta.
func (r *Reader) Read() (agentapi.HostStats, error) {
	var s agentapi.HostStats
	if err := r.readStat(&s); err != nil {
		return s, err
	}
	if err := r.readLoad(&s); err != nil {
		return s, err
	}
	if err := r.readMem(&s); err != nil {
		return s, err
	}
	if err := r.readUptime(&s); err != nil {
		return s, err
	}
	if err := r.readNet(&s); err != nil {
		return s, err
	}
	disks, err := r.readDisks()
	if err != nil {
		return s, err
	}
	s.Disks = disks
	return s, nil
}

func (r *Reader) file(parts ...string) ([]byte, error) {
	return os.ReadFile(filepath.Join(append([]string{r.Root}, parts...)...))
}

func (r *Reader) readStat(s *agentapi.HostStats) error {
	b, err := r.file("stat")
	if err != nil {
		return err
	}
	var total, idle uint64
	found := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		if f[0] == "cpu" {
			// user nice system idle iowait irq softirq steal; guest time is
			// already included in user/nice, so it is not summed again.
			if len(f) < 9 {
				return fmt.Errorf("host: short cpu line in stat")
			}
			var v [8]uint64
			for i := range v {
				if v[i], err = strconv.ParseUint(f[i+1], 10, 64); err != nil {
					return fmt.Errorf("host: parse stat: %w", err)
				}
				total += v[i]
			}
			idle = v[3] + v[4]
			found = true
		} else if strings.HasPrefix(f[0], "cpu") {
			s.NumCPU++
		}
	}
	if !found {
		return fmt.Errorf("host: no aggregate cpu line in stat")
	}
	if r.havePrev && total > r.prevTotal {
		dt := total - r.prevTotal
		di := idle - r.prevIdle
		if idle < r.prevIdle {
			di = 0
		}
		s.CPUPercent = 100 * float64(dt-min(di, dt)) / float64(dt)
	}
	r.prevTotal, r.prevIdle, r.havePrev = total, idle, true
	return nil
}

func (r *Reader) readLoad(s *agentapi.HostStats) error {
	b, err := r.file("loadavg")
	if err != nil {
		return err
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return fmt.Errorf("host: short loadavg")
	}
	for i, dst := range []*float64{&s.Load1, &s.Load5, &s.Load15} {
		if *dst, err = strconv.ParseFloat(f[i], 64); err != nil {
			return fmt.Errorf("host: parse loadavg: %w", err)
		}
	}
	return nil
}

func (r *Reader) readMem(s *agentapi.HostStats) error {
	b, err := r.file("meminfo")
	if err != nil {
		return err
	}
	targets := map[string]*uint64{
		"MemTotal:": &s.MemTotal, "MemAvailable:": &s.MemAvailable,
		"SwapTotal:": &s.SwapTotal, "SwapFree:": &s.SwapFree,
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		if dst, ok := targets[f[0]]; ok {
			kb, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				return fmt.Errorf("host: parse meminfo: %w", err)
			}
			*dst = kb * 1024
		}
	}
	return nil
}

func (r *Reader) readUptime(s *agentapi.HostStats) error {
	b, err := r.file("uptime")
	if err != nil {
		return err
	}
	f := strings.Fields(string(b))
	if len(f) < 1 {
		return fmt.Errorf("host: empty uptime")
	}
	up, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return fmt.Errorf("host: parse uptime: %w", err)
	}
	s.UptimeSec = uint64(up)
	return nil
}

func (r *Reader) readNet(s *agentapi.HostStats) error {
	b, err := r.file("net", "dev")
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok { // the two header lines have no colon-separated interface
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" || strings.HasPrefix(name, "docker") ||
			strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(f[0], 10, 64)
		tx, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		s.NetRxBytes += rx
		s.NetTxBytes += tx
	}
	return nil
}

// readDisks lists real filesystems from mounts. Bind mounts of the same device
// (common with Docker data dirs) are reported once, at the first mount point.
// Mounts whose statfs fails are skipped.
func (r *Reader) readDisks() ([]agentapi.Disk, error) {
	b, err := r.file("mounts")
	if err != nil {
		return nil, err
	}
	var disks []agentapi.Disk
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 || !realFS[f[2]] || seen[f[0]] {
			continue
		}
		total, free, err := r.Statfs(f[1])
		if err != nil {
			continue
		}
		seen[f[0]] = true
		disks = append(disks, agentapi.Disk{Mount: f[1], Total: total, Used: total - min(free, total)})
	}
	return disks, nil
}
