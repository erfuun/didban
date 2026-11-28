package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/moby/moby/client"
)

// maxInspectBody bounds the inspect response read from the daemon.
const maxInspectBody = 16 << 20

var errNotFound = errors.New("docker: no such container")

// backend is the slice of the Docker Engine API the Source needs. Tests
// replace it so no daemon is required.
type backend interface {
	listIDs(ctx context.Context, all bool) ([]string, error)
	inspectContainer(ctx context.Context, id string) (inspectJSON, error)
	containerStats(ctx context.Context, id string) (statsJSON, error)
	// containerLogs returns the raw log stream and whether it is a TTY
	// stream (not multiplexed).
	containerLogs(ctx context.Context, name string, since time.Time, follow bool) (io.ReadCloser, bool, error)
}

type engine struct {
	cli *client.Client
	// raw talks to the same daemon connection as cli. Inspect goes through it
	// instead of cli.ContainerInspect, because the client library would decode
	// the full response, Config.Env included, into its own types.
	raw  *http.Client
	base string // scheme and placeholder host; the dialer ignores the host

	// apiVersion returns the negotiated API version for raw requests.
	apiVersion func(ctx context.Context) (string, error)
	verMu      sync.Mutex
	verDone    bool
}

func newEngine() (*engine, error) {
	// The client negotiates the API version on the first request.
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	dial := cli.Dialer()
	e := &engine{
		cli:  cli,
		base: "http://docker",
		raw: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dial(ctx)
			},
			MaxIdleConns:    2,
			IdleConnTimeout: 30 * time.Second,
		}},
	}
	e.apiVersion = e.negotiatedVersion
	return e, nil
}

// negotiatedVersion makes sure the client has negotiated an API version, then
// returns it. Raw requests bypass the client's automatic negotiation, so the
// ping happens here. A failed ping is retried on the next call.
func (e *engine) negotiatedVersion(ctx context.Context) (string, error) {
	e.verMu.Lock()
	defer e.verMu.Unlock()
	if e.verDone {
		return e.cli.ClientVersion(), nil
	}
	if _, err := e.cli.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		return "", fmt.Errorf("docker api negotiation: %w", err)
	}
	e.verDone = true
	return e.cli.ClientVersion(), nil
}

func (e *engine) listIDs(ctx context.Context, all bool) ([]string, error) {
	res, err := e.cli.ContainerList(ctx, client.ContainerListOptions{All: all})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(res.Items))
	for _, c := range res.Items {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// getJSON decodes GET /containers/{id}/json into out, which should be a
// minimal local struct.
func (e *engine) getJSON(ctx context.Context, id string, out any) error {
	ver, err := e.apiVersion(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		e.base+"/v"+ver+"/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return err
	}
	resp, err := e.raw.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return errNotFound
	case resp.StatusCode != http.StatusOK:
		// The body is not echoed: keep daemon output out of error text.
		return fmt.Errorf("docker inspect %s: status %d", id, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxInspectBody)).Decode(out)
}

func (e *engine) inspectContainer(ctx context.Context, id string) (inspectJSON, error) {
	var raw inspectJSON
	err := e.getJSON(ctx, id, &raw)
	return raw, err
}

func (e *engine) containerStats(ctx context.Context, id string) (statsJSON, error) {
	// Without IncludePreviousSample the daemon leaves precpu_stats empty and
	// no CPU delta can be computed; it then samples twice, about 1s apart.
	res, err := e.cli.ContainerStats(ctx, id, client.ContainerStatsOptions{IncludePreviousSample: true})
	if err != nil {
		return statsJSON{}, err
	}
	defer res.Body.Close()
	var s statsJSON
	err = json.NewDecoder(res.Body).Decode(&s)
	return s, err
}

func (e *engine) containerLogs(ctx context.Context, name string, since time.Time, follow bool) (io.ReadCloser, bool, error) {
	var cfg struct {
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
	}
	if err := e.getJSON(ctx, name, &cfg); err != nil {
		return nil, false, err
	}
	opts := client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Follow:     follow,
	}
	if !since.IsZero() {
		opts.Since = fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond())
	}
	rc, err := e.cli.ContainerLogs(ctx, name, opts)
	if err != nil {
		return nil, false, err
	}
	return rc, cfg.Config.Tty, nil
}
