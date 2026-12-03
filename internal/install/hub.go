package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"didban/deploy"
	"didban/internal/pki"
)

// RemoteAgent is an agent on another host that the hub polls.
type RemoteAgent struct {
	Name string
	IP   net.IP
	// DB marks a PostgreSQL host: its agent reports units, journald logs and
	// PostgreSQL statistics instead of only host load.
	DB bool
}

// AppLabel maps a Compose project to a display label.
type AppLabel struct{ Project, Label string }

// HubOptions are the choices of `didban install hub`.
type HubOptions struct {
	HubIP        net.IP
	Name         string // name of the agent on this host
	Remote       []RemoteAgent
	Image        string // empty: the release image for this version
	Timezone     string
	Apps         []AppLabel
	SkipPassword bool
}

// DefaultApps are the Compose projects labelled in the UI when -app is not given.
var DefaultApps = []AppLabel{{"afraz-prod", "Afraz"}, {"scholaratlas-prod", "ScholarAtlas"}, {"didban", "Didban"}}

func (o HubOptions) image(version string) string {
	if o.Image != "" {
		return o.Image
	}
	if version == "" || version == "dev" {
		return "didban:local"
	}
	return DefaultImageRepo + ":" + strings.TrimPrefix(version, "v")
}

func readEmbedded(name string) ([]byte, error) { return deploy.Files.ReadFile(name) }

// InstallHub installs the agent and the hub on this host and writes a bundle
// for every remote agent.
func (s *Sys) InstallHub(o HubOptions) error {
	if o.HubIP == nil {
		return errors.New("a hub IP is required (-hub-ip)")
	}
	if err := s.CheckRoot(); err != nil {
		return err
	}
	if o.Name == "" {
		o.Name = "risweb"
	}
	if len(o.Apps) == 0 {
		o.Apps = DefaultApps
	}
	if o.Timezone == "" {
		o.Timezone = "UTC"
	}
	if out, err := s.Run("docker", "compose", "version"); err != nil {
		return fmt.Errorf("docker compose is required: %w: %s", err, strings.TrimSpace(string(out)))
	}

	if err := s.installBinary(); err != nil {
		return err
	}
	if err := s.ensureAccount("docker"); err != nil {
		return err
	}
	for _, d := range []struct {
		path  string
		mode  os.FileMode
		owner string
		group string
	}{
		{EtcDir, 0o750, "root", "didban"},
		{PKIDir, 0o700, "root", "root"},
		{HubDir, 0o750, "65532", "65532"},
		{BundleDir, 0o700, "root", "root"},
	} {
		if err := s.mkdir(d.path, d.mode, d.owner, d.group); err != nil {
			return err
		}
	}

	if err := s.ensureCerts(o); err != nil {
		return err
	}
	if err := s.distributeCerts(o.Name); err != nil {
		return err
	}

	// Local agent.
	agentCfg := map[string]any{
		"name":      o.Name,
		"listen":    "unix:/run/didban/agent.sock",
		"proc_root": "/proc",
		"docker":    true,
		"actions":   false,
		"checks":    map[string]any{"http": true, "systemd": true, "exec": true},
		"tls": map[string]string{
			"ca":   EtcDir + "/ca.crt",
			"cert": EtcDir + "/agent-" + o.Name + ".crt",
			"key":  EtcDir + "/agent-" + o.Name + ".key",
		},
	}
	b, err := jsonBytes(agentCfg)
	if err != nil {
		return err
	}
	if _, err := s.putIfAbsent(EtcDir+"/agent.json", b, 0o640, "root", "didban"); err != nil {
		return err
	}
	unit, err := readEmbedded("didban-agent.service")
	if err != nil {
		return err
	}
	tmpfiles, err := readEmbedded("didban.tmpfiles.conf")
	if err != nil {
		return err
	}
	if err := s.startAgentService(unit, tmpfiles); err != nil {
		return err
	}

	// Hub.
	agents := []map[string]string{{"name": o.Name, "address": "unix:/run/didban/agent.sock"}}
	for _, r := range o.Remote {
		agents = append(agents, map[string]string{"name": r.Name, "address": fmt.Sprintf("tcp:%s:%d", r.IP, AgentPort)})
	}
	apps := make([]map[string]string, 0, len(o.Apps))
	for _, a := range o.Apps {
		apps = append(apps, map[string]string{"project": a.Project, "label": a.Label})
	}
	hubCfg := map[string]any{
		"listen":       "0.0.0.0:8443",
		"data_dir":     "/data",
		"loki_url":     "http://loki:3100",
		"web_tls":      map[string]string{"cert": "/etc/didban/hub-web.crt", "key": "/etc/didban/hub-web.key"},
		"pki":          map[string]string{"ca": "/etc/didban/ca.crt", "cert": "/etc/didban/hub-client.crt", "key": "/etc/didban/hub-client.key"},
		"public_url":   fmt.Sprintf("https://%s:8443", o.HubIP),
		"timezone":     o.Timezone,
		"heartbeat_at": "08:00",
		"agents":       agents,
		"apps":         apps,
	}
	if b, err = jsonBytes(hubCfg); err != nil {
		return err
	}
	if _, err := s.putIfAbsent(HubDir+"/hub.json", b, 0o644, "65532", "65532"); err != nil {
		return err
	}

	gid, err := s.groupID("didban")
	if err != nil {
		return err
	}
	env := "DIDBAN_AGENT_GID=" + gid + "\nDIDBAN_IMAGE=" + o.image(s.Version) + "\n"
	if err := s.put(EtcDir+"/compose.env", []byte(env), 0o600, "root", "root"); err != nil {
		return err
	}
	loki, err := readEmbedded("loki.yaml")
	if err != nil {
		return err
	}
	if err := s.put(EtcDir+"/loki.yaml", loki, 0o644, "root", "root"); err != nil {
		return err
	}
	compose, err := readEmbedded("compose.yml")
	if err != nil {
		return err
	}
	if !bytes.Contains(compose, []byte(composeHubAddr)) {
		return errors.New("internal error: deploy/compose.yml no longer publishes " + composeHubAddr)
	}
	compose = bytes.ReplaceAll(compose, []byte(composeHubAddr), []byte(o.HubIP.String()+":8443"))
	if err := s.put(EtcDir+"/compose.yml", compose, 0o644, "root", "root"); err != nil {
		return err
	}

	composeArgs := []string{"compose", "--env-file", EtcDir + "/compose.env", "-f", EtcDir + "/compose.yml"}
	s.logf("starting the hub and Loki (this pulls %s)...", o.image(s.Version))
	if err := s.mustRun("docker", append(append([]string{}, composeArgs...), "up", "-d")...); err != nil {
		return fmt.Errorf("%w\n(if the image cannot be pulled, build it with `docker build -t didban:local .` and re-run with -image didban:local)", err)
	}

	for _, r := range o.Remote {
		if err := s.writeBundle(r, o.HubIP); err != nil {
			return err
		}
	}

	if !o.SkipPassword {
		s.setAdminPassword(composeArgs)
	}

	s.logf("\nDone. Open https://%s:8443/ (the certificate is signed by %s/ca.crt).", o.HubIP, PKIDir)
	for _, r := range o.Remote {
		s.logf("\nNext, on %s (%s):", r.Name, r.IP)
		s.logf("  scp %s/agent-%s.tar.gz root@%s:/root/", BundleDir, r.Name, r.IP)
		s.logf("  ssh root@%s 'didban install agent -bundle /root/agent-%s.tar.gz'", r.IP, r.Name)
	}
	return nil
}

// passwordAttempts is how many times the installer asks for the admin password.
const passwordAttempts = 3

// setAdminPassword asks for the admin password, retrying when it is rejected
// (too short, or the two entries differ). The hub is already running by now,
// so giving up is a warning with the command to run later, not an install failure.
func (s *Sys) setAdminPassword(composeArgs []string) {
	args := append(append([]string{}, composeArgs...), "exec", "hub", "/didban", "user", "set-password", "-data", "/data")
	for i := 1; i <= passwordAttempts; i++ {
		s.logf("\nChoose the admin password for the web UI (at least 12 characters):")
		if err := s.RunTTY("docker", args...); err == nil {
			return
		}
		if i < passwordAttempts {
			s.logf("That password was not accepted. Try again (%d of %d).", i+1, passwordAttempts)
		}
	}
	s.logf("\nWARNING  the admin password is not set, so nobody can log in yet. The hub itself is installed.\n         Set it with: sudo docker %s", strings.Join(args, " "))
}

const composeHubAddr = "192.168.51.33:8443"

func (s *Sys) groupID(name string) (string, error) {
	if s.Root != "" {
		return "999", nil
	}
	id, err := lookupID(name, true)
	return fmt.Sprint(id), err
}

// ensureCerts creates the CA and every certificate that does not exist yet.
func (s *Sys) ensureCerts(o HubOptions) error {
	pkiDir := s.path(PKIDir)
	specs := []pki.AgentSpec{{Name: o.Name}}
	for _, r := range o.Remote {
		specs = append(specs, pki.AgentSpec{Name: r.Name, IP: r.IP})
	}
	if _, err := os.Stat(filepath.Join(pkiDir, "ca.crt")); err != nil {
		if err := pki.Init(pkiDir, o.HubIP, specs); err != nil {
			return err
		}
		s.logf("created  CA and certificates in %s", PKIDir)
		return nil
	}
	for _, a := range specs {
		if _, err := os.Stat(filepath.Join(pkiDir, "agent-"+a.Name+".crt")); err == nil {
			continue
		}
		if err := pki.AddAgent(pkiDir, a); err != nil {
			return err
		}
		s.logf("created  certificate for %s", a.Name)
	}
	return nil
}

// distributeCerts copies certificates to where the hub container and the local
// agent read them. Only the CA certificate and the leaves leave PKIDir.
func (s *Sys) distributeCerts(agent string) error {
	for _, f := range []struct {
		name, owner, group string
		mode               os.FileMode
	}{
		{"ca.crt", "65532", "65532", 0o644},
		{"hub-web.crt", "65532", "65532", 0o644},
		{"hub-client.crt", "65532", "65532", 0o644},
		{"hub-web.key", "65532", "65532", 0o600},
		{"hub-client.key", "65532", "65532", 0o600},
	} {
		if err := s.copyFile(PKIDir+"/"+f.name, HubDir+"/"+f.name, f.mode, f.owner, f.group); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		name, owner, group string
		mode               os.FileMode
	}{
		{"ca.crt", "root", "didban", 0o644},
		{"agent-" + agent + ".crt", "root", "didban", 0o644},
		{"agent-" + agent + ".key", "didban", "didban", 0o600},
	} {
		if err := s.copyFile(PKIDir+"/"+f.name, EtcDir+"/"+f.name, f.mode, f.owner, f.group); err != nil {
			return err
		}
	}
	return nil
}

// writeBundle packs everything a remote host needs: its certificate, key, the
// CA certificate, its agent config and the hub IP for the firewall hint.
func (s *Sys) writeBundle(r RemoteAgent, hubIP net.IP) error {
	cfg := map[string]any{
		"name":   r.Name,
		"listen": fmt.Sprintf("tcp:%s:%d", r.IP, AgentPort),
		"docker": false,
		"tls": map[string]string{
			"ca":   EtcDir + "/ca.crt",
			"cert": EtcDir + "/agent-" + r.Name + ".crt",
			"key":  EtcDir + "/agent-" + r.Name + ".key",
		},
	}
	if r.DB {
		cfg["units"] = []string{"postgresql@*.service", "afraz-pgbackrest-*", "afraz-backup-*"}
		cfg["journal"] = true
		cfg["postgres"] = map[string]string{"socket_dir": "/var/run/postgresql", "user": "didban", "database": "postgres"}
		cfg["checks"] = map[string]any{"postgres": true, "backups": true}
	}
	cfgJSON, err := jsonBytes(cfg)
	if err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
		mode int64
	}{
		{"agent.json", cfgJSON, 0o640},
		{"hub-ip", []byte(s.sourceIPFor(r.IP, hubIP).String() + "\n"), 0o644},
	}
	for _, n := range []struct {
		name string
		mode int64
	}{{"ca.crt", 0o644}, {"agent-" + r.Name + ".crt", 0o644}, {"agent-" + r.Name + ".key", 0o600}} {
		d, err := os.ReadFile(s.path(PKIDir + "/" + n.name))
		if err != nil {
			return err
		}
		files = append(files, struct {
			name string
			data []byte
			mode int64
		}{n.name, d, n.mode})
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := tw.Write(f.data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := s.put(BundleDir+"/agent-"+r.Name+".tar.gz", buf.Bytes(), 0o600, "root", "root"); err != nil {
		return err
	}
	s.logf("wrote    %s/agent-%s.tar.gz (contains a private key: keep it private, delete it after copying)", BundleDir, r.Name)
	return nil
}

// sourceIPFor returns the address this host uses to reach ip, which is what the
// remote firewall sees. It can differ from the hub IP when the two hosts are on
// another network than the UI's. It falls back to fallback when it cannot tell.
func (s *Sys) sourceIPFor(ip, fallback net.IP) net.IP {
	out, err := s.Run("ip", "route", "get", ip.String())
	if err != nil {
		return fallback
	}
	f := strings.Fields(string(out))
	for i, w := range f {
		if w == "src" && i+1 < len(f) {
			if a := net.ParseIP(f[i+1]); a != nil {
				return a
			}
		}
	}
	return fallback
}

// readBundle unpacks a bundle into memory. Only the expected file names are accepted.
func readBundle(path string) (map[string][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%s is not a didban bundle: %w", path, err)
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Name != filepath.Base(h.Name) || h.Typeflag != tar.TypeReg || h.Size > 1<<20 {
			return nil, fmt.Errorf("unexpected entry %q in bundle", h.Name)
		}
		if files[h.Name], err = io.ReadAll(io.LimitReader(tr, 1<<20)); err != nil {
			return nil, err
		}
	}
	return files, nil
}
