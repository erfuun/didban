// Package install sets up the hub and the agents on a host with one command.
// It performs the steps of docs/operations/install.md and add-risdb.md.
package install

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// Paths on the host, relative to Sys.Root.
const (
	EtcDir    = "/etc/didban"
	PKIDir    = "/etc/didban/pki"
	HubDir    = "/etc/didban/hub"
	BundleDir = "/etc/didban/bundles"
	BinPath   = "/usr/local/bin/didban"
	// AgentPort is the TCP port a remote agent listens on.
	AgentPort = 45880
	// DefaultImageRepo is where release images are published.
	DefaultImageRepo = "ghcr.io/erfuun/didban"
	hubUID           = 65532 // the nonroot user of the distroless image
)

// Sys is everything the installer touches outside its own memory, so tests can
// run it against a temporary root with a fake command runner.
type Sys struct {
	// Root is prepended to every host path; empty on a real host. A non-empty
	// Root also disables ownership changes (tests do not run as root).
	Root string
	// Self is the binary to install at BinPath.
	Self string
	// Version is the version of Self, used to choose the default image.
	Version string
	// Run executes a command and returns its combined output.
	Run func(name string, args ...string) ([]byte, error)
	// RunTTY executes a command wired to the terminal.
	RunTTY func(name string, args ...string) error
	Out    io.Writer
}

// NewSys returns a Sys for the real host.
func NewSys(version string, out io.Writer) (*Sys, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return &Sys{
		Self:    self,
		Version: version,
		Out:     out,
		Run: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
		RunTTY: func(name string, args ...string) error {
			c := exec.Command(name, args...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			return c.Run()
		},
	}, nil
}

func (s *Sys) path(p string) string { return filepath.Join(s.Root, p) }

func (s *Sys) logf(format string, a ...any) { fmt.Fprintf(s.Out, format+"\n", a...) }

func (s *Sys) mustRun(name string, args ...string) error {
	out, err := s.Run(name, args...)
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// CheckRoot fails unless the process may change the host.
func (s *Sys) CheckRoot() error {
	if s.Root == "" && os.Geteuid() != 0 {
		return errors.New("run it as root, for example: sudo didban install ...")
	}
	return nil
}

func (s *Sys) chown(p, owner, group string) error {
	if s.Root != "" {
		return nil
	}
	uid, gid := -1, -1
	if owner != "" {
		id, err := lookupID(owner, false)
		if err != nil {
			return err
		}
		uid = id
	}
	if group != "" {
		id, err := lookupID(group, true)
		if err != nil {
			return err
		}
		gid = id
	}
	return os.Chown(p, uid, gid)
}

// lookupID resolves a user or group name, or a literal numeric id.
func lookupID(name string, group bool) (int, error) {
	if n, err := strconv.Atoi(name); err == nil {
		return n, nil
	}
	if group {
		g, err := user.LookupGroup(name)
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(g.Gid)
	}
	u, err := user.Lookup(name)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(u.Uid)
}

func (s *Sys) mkdir(p string, mode fs.FileMode, owner, group string) error {
	full := s.path(p)
	if err := os.MkdirAll(full, mode); err != nil {
		return err
	}
	if err := os.Chmod(full, mode); err != nil {
		return err
	}
	return s.chown(full, owner, group)
}

// put writes a file atomically with the given mode and owner.
func (s *Sys) put(p string, data []byte, mode fs.FileMode, owner, group string) error {
	full := s.path(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	if err := s.chown(tmp, owner, group); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, full)
}

// putIfAbsent writes the file only when it does not exist, so a re-run never
// overwrites an operator's edits. It reports whether it wrote.
func (s *Sys) putIfAbsent(p string, data []byte, mode fs.FileMode, owner, group string) (bool, error) {
	if _, err := os.Stat(s.path(p)); err == nil {
		s.logf("kept     %s (already exists)", p)
		return false, nil
	}
	if err := s.put(p, data, mode, owner, group); err != nil {
		return false, err
	}
	s.logf("wrote    %s", p)
	return true, nil
}

func (s *Sys) copyFile(src, dst string, mode fs.FileMode, owner, group string) error {
	b, err := os.ReadFile(s.path(src))
	if err != nil {
		return err
	}
	return s.put(dst, b, mode, owner, group)
}

// ensureAccount creates the didban group and user, and adds the user to extra
// groups that exist on the host.
func (s *Sys) ensureAccount(extraGroups ...string) error {
	if s.Root != "" {
		_, _ = s.Run("id", "didban") // recorded by test runners; nothing to do
		return nil
	}
	if _, err := user.LookupGroup("didban"); err != nil {
		if err := s.mustRun("groupadd", "--system", "didban"); err != nil {
			return err
		}
		s.logf("created  group didban")
	}
	if _, err := user.Lookup("didban"); err != nil {
		if err := s.mustRun("useradd", "--system", "--gid", "didban", "--no-create-home", "--shell", "/usr/sbin/nologin", "didban"); err != nil {
			return err
		}
		s.logf("created  user didban")
	}
	for _, g := range extraGroups {
		if _, err := user.LookupGroup(g); err != nil {
			s.logf("note     group %s does not exist; skipped", g)
			continue
		}
		if err := s.mustRun("usermod", "-aG", g, "didban"); err != nil {
			return err
		}
	}
	return nil
}

// installBinary copies this executable to BinPath unless it already is that file.
func (s *Sys) installBinary() error {
	dst := s.path(BinPath)
	if a, err := os.Stat(s.Self); err == nil {
		if b, err := os.Stat(dst); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	data, err := os.ReadFile(s.Self)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := s.put(BinPath, data, 0o755, "root", "root"); err != nil {
		return err
	}
	s.logf("wrote    %s", BinPath)
	return nil
}

func (s *Sys) startAgentService(unit []byte, tmpfiles []byte) error {
	if tmpfiles != nil {
		if err := s.put("/etc/tmpfiles.d/didban.conf", tmpfiles, 0o644, "root", "root"); err != nil {
			return err
		}
		if err := s.mustRun("systemd-tmpfiles", "--create", "/etc/tmpfiles.d/didban.conf"); err != nil {
			return err
		}
	}
	if err := s.put("/etc/systemd/system/didban-agent.service", unit, 0o644, "root", "root"); err != nil {
		return err
	}
	if err := s.mustRun("systemctl", "daemon-reload"); err != nil {
		return err
	}
	// restart, not just enable --now, so a re-run picks up a new binary or config.
	if err := s.mustRun("systemctl", "enable", "didban-agent"); err != nil {
		return err
	}
	if err := s.mustRun("systemctl", "restart", "didban-agent"); err != nil {
		return err
	}
	s.logf("started  didban-agent")
	return nil
}

func jsonBytes(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := jsonEncoder(&buf)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
