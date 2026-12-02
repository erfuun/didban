package checks

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"didban/internal/agentapi"
)

const (
	slowResponse = 3 * time.Second
	certWarnDays = 14
	certFailDays = 3
	maxProbeBody = 64 << 10
)

// HTTPProbe is a GET health probe. Redirects are not followed: a health URL
// that redirects is not healthy.
type HTTPProbe struct {
	URL string
	// DialAddr, when set, is where the connection goes instead of the host in
	// URL (like curl --resolve). The URL host still names the server for the
	// Host header and for certificate verification.
	DialAddr string
	// TLS replaces the default client TLS settings; nil verifies against the
	// system CAs. Tests use it to trust their own server.
	TLS *tls.Config
	Now func() time.Time
}

func (p HTTPProbe) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Check runs the probe once.
func (p HTTPProbe) Check(ctx context.Context) Outcome {
	var dialer net.Dialer
	tr := &http.Transport{
		TLSClientConfig:   p.TLS,
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if p.DialAddr != "" {
				addr = p.DialAddr
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return Outcome{Status: agentapi.CheckFail, Summary: err.Error()}
	}
	req.Header.Set("User-Agent", "didban-agent")
	start := p.now()
	resp, err := client.Do(req)
	if err != nil {
		return Outcome{Status: agentapi.CheckFail, Summary: "request failed: " + shortErr(err)}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxProbeBody))
	elapsed := p.now().Sub(start)

	out := Outcome{Metrics: map[string]float64{"latency_ms": float64(elapsed.Milliseconds())}}
	summary := fmt.Sprintf("HTTP %d in %d ms", resp.StatusCode, elapsed.Milliseconds())
	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		out.Status = agentapi.CheckFail
	case elapsed >= slowResponse:
		out.Status = agentapi.CheckWarn
		summary += " (slow)"
	default:
		out.Status = agentapi.CheckOK
	}

	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		days := int(resp.TLS.PeerCertificates[0].NotAfter.Sub(p.now()).Hours() / 24)
		out.Metrics["cert_days"] = float64(days)
		summary += fmt.Sprintf("; certificate expires in %d days", days)
		switch {
		case days < certFailDays:
			out.Status = agentapi.CheckFail
		case days < certWarnDays && out.Status == agentapi.CheckOK:
			out.Status = agentapi.CheckWarn
		}
	}
	out.Summary = summary
	return out
}

// shortErr drops the URL that net/http prefixes to transport errors.
func shortErr(err error) string {
	if ue, ok := err.(interface{ Unwrap() error }); ok && ue.Unwrap() != nil {
		return ue.Unwrap().Error()
	}
	return err.Error()
}
