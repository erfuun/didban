package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func initDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	agents := []AgentSpec{{Name: "risweb"}, {Name: "risdb", IP: net.ParseIP("10.0.200.42")}}
	if err := Init(dir, net.ParseIP("192.168.51.33"), agents); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return dir
}

func TestInitWritesAllFiles(t *testing.T) {
	dir := initDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 10 {
		t.Fatalf("got %d files, want 10", len(entries))
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".key") || runtime.GOOS == "windows" {
			continue
		}
		info, _ := e.Info()
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v, want 0600", e.Name(), info.Mode().Perm())
		}
	}
}

func TestInitRefusesToOverwrite(t *testing.T) {
	dir := initDir(t)
	err := Init(dir, net.ParseIP("192.168.51.33"), []AgentSpec{{Name: "risweb"}})
	if err == nil {
		t.Fatal("second Init into the same dir must fail")
	}
}

func TestInitRejectsBadAgentName(t *testing.T) {
	err := Init(t.TempDir(), net.ParseIP("192.168.51.33"), []AgentSpec{{Name: "Bad_Name"}})
	if err == nil {
		t.Fatal("invalid agent name must be rejected")
	}
}

func startAgent(t *testing.T, dir string) *httptest.Server {
	t.Helper()
	cfg, err := ServerTLS(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "agent-risweb.crt"), filepath.Join(dir, "agent-risweb.key"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = cfg
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func hubClient(t *testing.T, dir, serverName string) *http.Client {
	t.Helper()
	cfg, err := ClientTLS(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "hub-client.crt"), filepath.Join(dir, "hub-client.key"), serverName)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
}

func TestMutualTLSHandshake(t *testing.T) {
	dir := initDir(t)
	srv := startAgent(t, dir)
	resp, err := hubClient(t, dir, "risweb").Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestServerRejectsClientFromOtherCA(t *testing.T) {
	dir := initDir(t)
	other := initDir(t)
	srv := startAgent(t, dir)
	cfg, err := ClientTLS(filepath.Join(dir, "ca.crt"), filepath.Join(other, "hub-client.crt"), filepath.Join(other, "hub-client.key"), "risweb")
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
	if resp, err := c.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected handshake failure for client from another CA")
	}
}

func TestClientRejectsWrongServerName(t *testing.T) {
	dir := initDir(t)
	srv := startAgent(t, dir)
	if resp, err := hubClient(t, dir, "risdb").Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected server name mismatch error")
	}
}

func readCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		t.Fatalf("%s: no PEM block", path)
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readKey(t *testing.T, path string) *ecdsa.PrivateKey {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		t.Fatalf("%s: no PEM block", path)
	}
	k, err := x509.ParseECPrivateKey(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestInitFileNames(t *testing.T) {
	dir := initDir(t)
	for _, b := range []string{"ca", "hub-web", "hub-client", "agent-risweb", "agent-risdb"} {
		for _, ext := range []string{".crt", ".key"} {
			if _, err := os.Stat(filepath.Join(dir, b+ext)); err != nil {
				t.Errorf("missing %s%s: %v", b, ext, err)
			}
		}
	}
}

func TestCertificateProperties(t *testing.T) {
	dir := initDir(t)
	near := func(got time.Duration, years int) bool {
		d := got - time.Duration(years)*365*24*time.Hour
		return d < 24*time.Hour && d > -24*time.Hour
	}
	hasIP := func(c *x509.Certificate, ip string) bool {
		for _, a := range c.IPAddresses {
			if a.Equal(net.ParseIP(ip)) {
				return true
			}
		}
		return false
	}

	ca := readCert(t, filepath.Join(dir, "ca.crt"))
	if !ca.IsCA || !ca.BasicConstraintsValid || ca.MaxPathLen != 0 || !ca.MaxPathLenZero {
		t.Errorf("CA constraints wrong: IsCA=%v MaxPathLen=%d zero=%v", ca.IsCA, ca.MaxPathLen, ca.MaxPathLenZero)
	}
	if !near(ca.NotAfter.Sub(ca.NotBefore), 10) {
		t.Errorf("CA lifetime %v, want ~10y", ca.NotAfter.Sub(ca.NotBefore))
	}

	type leaf struct {
		base, cn, dns, ip string
		eku               x509.ExtKeyUsage
	}
	for _, l := range []leaf{
		{"hub-web", "", "", "192.168.51.33", x509.ExtKeyUsageServerAuth},
		{"hub-client", "didban-hub", "", "", x509.ExtKeyUsageClientAuth},
		{"agent-risweb", "", "risweb", "", x509.ExtKeyUsageServerAuth},
		{"agent-risdb", "", "risdb", "10.0.200.42", x509.ExtKeyUsageServerAuth},
	} {
		c := readCert(t, filepath.Join(dir, l.base+".crt"))
		if len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != l.eku {
			t.Errorf("%s: EKU %v, want [%v]", l.base, c.ExtKeyUsage, l.eku)
		}
		if l.cn != "" && c.Subject.CommonName != l.cn {
			t.Errorf("%s: CN %q, want %q", l.base, c.Subject.CommonName, l.cn)
		}
		if l.dns != "" && (len(c.DNSNames) != 1 || c.DNSNames[0] != l.dns) {
			t.Errorf("%s: DNS SANs %v, want [%s]", l.base, c.DNSNames, l.dns)
		}
		if l.ip != "" && !hasIP(c, l.ip) {
			t.Errorf("%s: missing IP SAN %s (have %v)", l.base, l.ip, c.IPAddresses)
		}
		if l.ip == "" && len(c.IPAddresses) != 0 {
			t.Errorf("%s: unexpected IP SANs %v", l.base, c.IPAddresses)
		}
		if c.IsCA {
			t.Errorf("%s: leaf must not be a CA", l.base)
		}
		if !near(c.NotAfter.Sub(c.NotBefore), 5) {
			t.Errorf("%s: lifetime %v, want ~5y", l.base, c.NotAfter.Sub(c.NotBefore))
		}
		if pk, ok := c.PublicKey.(*ecdsa.PublicKey); !ok || pk.Curve != elliptic.P256() {
			t.Errorf("%s: public key is not ECDSA P-256", l.base)
		}
		if c.CheckSignatureFrom(ca) != nil {
			t.Errorf("%s: not signed by CA", l.base)
		}
	}
	for _, b := range []string{"ca", "hub-web", "hub-client", "agent-risweb", "agent-risdb"} {
		if readKey(t, filepath.Join(dir, b+".key")).Curve != elliptic.P256() {
			t.Errorf("%s.key is not P-256", b)
		}
	}
}

// TestServerEnforcesHubCN issues ClientAuth leaves from the same CA so chain and
// EKU verification pass and only the CN check in VerifyPeerCertificate can decide.
func TestServerEnforcesHubCN(t *testing.T) {
	dir := initDir(t)
	srv := startAgent(t, dir)
	ca := readCert(t, filepath.Join(dir, "ca.crt"))
	caKey := readKey(t, filepath.Join(dir, "ca.key"))

	try := func(cn string) error {
		tmpl := &x509.Certificate{
			Subject:     pkix.Name{CommonName: cn},
			NotBefore:   time.Now().Add(-time.Minute),
			NotAfter:    time.Now().Add(time.Hour),
			KeyUsage:    x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		certPEM, key, err := signLeaf(tmpl, ca, caKey)
		if err != nil {
			t.Fatal(err)
		}
		kd, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		pair, err := tls.X509KeyPair(certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := ClientTLS(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "hub-client.crt"), filepath.Join(dir, "hub-client.key"), "risweb")
		if err != nil {
			t.Fatal(err)
		}
		cfg.Certificates = []tls.Certificate{pair}
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
		resp, err := c.Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}

	if err := try("didban-hub"); err != nil {
		t.Fatalf("positive control (CN didban-hub) failed: %v", err)
	}
	if err := try("not-hub"); err == nil {
		t.Fatal("ClientAuth cert with CN not-hub must be rejected by the CN check")
	}
}
