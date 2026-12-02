// Package pki generates and loads the mutual-TLS material shared by the hub and agents.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// HubClientCN is the subject common name every agent requires from the hub.
const HubClientCN = "didban-hub"

const (
	caLifetime   = 10 * 365 * 24 * time.Hour
	leafLifetime = 5 * 365 * 24 * time.Hour
)

// agentNameRE mirrors the agent name rule enforced by the config package.
var agentNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// AgentSpec describes one agent certificate. IP may be nil for unix-socket agents.
type AgentSpec struct {
	Name string
	IP   net.IP
}

type pemFile struct {
	name string
	data []byte
	mode os.FileMode
}

// Init writes a fresh CA plus hub and agent certificates into outDir.
// It refuses to touch any pre-existing file, so a CA is never silently replaced.
func Init(outDir string, hubIP net.IP, agents []AgentSpec) error {
	if hubIP == nil {
		return errors.New("pki: hub IP is required")
	}
	seen := map[string]bool{}
	for _, a := range agents {
		if !agentNameRE.MatchString(a.Name) {
			return fmt.Errorf("pki: invalid agent name %q", a.Name)
		}
		if seen[a.Name] {
			return fmt.Errorf("pki: duplicate agent %q", a.Name)
		}
		seen[a.Name] = true
	}

	caCert, caKey, caPEM, err := newCA()
	if err != nil {
		return err
	}
	files, err := pemPair("ca", caPEM, caKey)
	if err != nil {
		return err
	}

	now := time.Now()
	leaves := []struct {
		base string
		tmpl x509.Certificate
	}{
		{"hub-web", x509.Certificate{
			Subject:     pkix.Name{CommonName: "didban-hub-web"},
			IPAddresses: []net.IP{hubIP},
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}},
		{"hub-client", x509.Certificate{
			Subject:     pkix.Name{CommonName: HubClientCN},
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}},
	}
	for _, a := range agents {
		leaves = append(leaves, struct {
			base string
			tmpl x509.Certificate
		}{"agent-" + a.Name, agentTemplate(a)})
	}
	for _, l := range leaves {
		tmpl := l.tmpl
		tmpl.NotBefore = now.Add(-time.Minute)
		tmpl.NotAfter = now.Add(leafLifetime)
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature
		certPEM, key, err := signLeaf(&tmpl, caCert, caKey)
		if err != nil {
			return err
		}
		pair, err := pemPair(l.base, certPEM, key)
		if err != nil {
			return err
		}
		files = append(files, pair...)
	}
	return writeAll(outDir, files)
}

// agentTemplate is the certificate an agent presents to the hub.
func agentTemplate(a AgentSpec) x509.Certificate {
	t := x509.Certificate{
		Subject:     pkix.Name{CommonName: a.Name},
		DNSNames:    []string{a.Name},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if a.IP != nil {
		t.IPAddresses = []net.IP{a.IP}
	}
	return t
}

// AddAgent issues a certificate for one more agent from the CA that Init
// wrote to dir, so a host can be added without replacing the CA or any
// certificate already deployed. It writes agent-NAME.crt and agent-NAME.key
// and refuses to overwrite either.
func AddAgent(dir string, a AgentSpec) error {
	if !agentNameRE.MatchString(a.Name) {
		return fmt.Errorf("pki: invalid agent name %q", a.Name)
	}
	caCert, caKey, err := loadCA(dir)
	if err != nil {
		return err
	}
	tmpl := agentTemplate(a)
	now := time.Now()
	tmpl.NotBefore = now.Add(-time.Minute)
	tmpl.NotAfter = now.Add(leafLifetime)
	if tmpl.NotAfter.After(caCert.NotAfter) {
		tmpl.NotAfter = caCert.NotAfter
	}
	tmpl.KeyUsage = x509.KeyUsageDigitalSignature
	certPEM, key, err := signLeaf(&tmpl, caCert, caKey)
	if err != nil {
		return err
	}
	files, err := pemPair("agent-"+a.Name, certPEM, key)
	if err != nil {
		return err
	}
	return writeAll(dir, files)
}

// loadCA reads ca.crt and ca.key from dir and checks that they belong together.
func loadCA(dir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certPEM, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, nil, fmt.Errorf("pki: read CA certificate: %w", err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, "ca.key"))
	if err != nil {
		return nil, nil, fmt.Errorf("pki: read CA key: %w", err)
	}
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	if cb == nil || cb.Type != "CERTIFICATE" || kb == nil || kb.Type != "EC PRIVATE KEY" {
		return nil, nil, errors.New("pki: ca.crt or ca.key is not a PEM certificate and EC private key")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("pki: parse CA certificate: %w", err)
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("pki: parse CA key: %w", err)
	}
	if !cert.IsCA {
		return nil, nil, errors.New("pki: ca.crt is not a CA certificate")
	}
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pub.Equal(&key.PublicKey) {
		return nil, nil, errors.New("pki: ca.key does not belong to ca.crt")
	}
	if time.Now().After(cert.NotAfter) {
		return nil, nil, errors.New("pki: the CA certificate has expired")
	}
	return cert, key, nil
}

func newCA() (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := newSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "didban-ca"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(caLifetime),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

func signLeaf(tmpl *x509.Certificate, ca *x509.Certificate, caKey *ecdsa.PrivateKey) ([]byte, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	if tmpl.SerialNumber, err = newSerial(); err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key, nil
}

func newSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func pemPair(base string, certPEM []byte, key *ecdsa.PrivateKey) ([]pemFile, error) {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	return []pemFile{
		{base + ".crt", certPEM, 0o644},
		{base + ".key", keyPEM, 0o600},
	}, nil
}

// writeAll creates every file with O_EXCL after checking that none exists,
// so a conflict aborts before anything is written in the common case.
func writeAll(dir string, files []pemFile) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(dir, f.name)); err == nil {
			return fmt.Errorf("pki: %s already exists; refusing to overwrite", filepath.Join(dir, f.name))
		}
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		fh, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, f.mode)
		if err != nil {
			return err
		}
		_, werr := fh.Write(f.data)
		if cerr := fh.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return werr
		}
	}
	return nil
}
