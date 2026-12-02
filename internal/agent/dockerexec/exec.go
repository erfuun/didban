//go:build !noexec

// Package dockerexec runs a fixed command inside a running Compose service
// container. It is the only place in the agent that can start a process, and it
// is compiled out with the noexec build tag.
package dockerexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// Available reports whether this binary can run commands in containers.
const Available = true

// pollEvery is how often a finished exec is looked for after its output ends.
const pollEvery = 100 * time.Millisecond

// Runner starts commands through the Docker Engine API. Runs are serialized:
// one command at a time across all callers.
type Runner struct {
	cli *client.Client
	mu  sync.Mutex
}

// New connects to the Docker Engine described by the environment.
func New() (*Runner, error) {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	return &Runner{cli: cli}, nil
}

// Run executes argv in the running container of project/service and returns
// the exit code and the combined stdout and stderr, cut at maxOut bytes. The
// argv comes from code, never from a request. A command that outlives ctx is
// abandoned: Docker cannot signal an exec, so the process may keep running in
// the container, which is why the next run waits for this one to return.
func (r *Runner) Run(ctx context.Context, project, service string, argv []string, maxOut int) (code int, out string, err error) {
	if len(argv) == 0 {
		return 0, "", errors.New("exec: empty command")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	id, err := r.find(ctx, project, service)
	if err != nil {
		return 0, "", err
	}
	created, err := r.cli.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStdout: true, AttachStderr: true, Cmd: argv,
	})
	if err != nil {
		return 0, "", fmt.Errorf("exec create: %w", err)
	}
	att, err := r.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, "", fmt.Errorf("exec start: %w", err)
	}
	defer att.Close()
	// Closing the connection on cancellation unblocks the read below.
	stop := context.AfterFunc(ctx, att.Close)
	defer stop()

	buf := &capped{max: maxOut}
	if _, err := stdcopy.StdCopy(buf, buf, att.Reader); err != nil && ctx.Err() == nil {
		return 0, buf.String(), fmt.Errorf("exec output: %w", err)
	}
	if ctx.Err() != nil {
		return 0, buf.String(), ctx.Err()
	}
	for {
		ins, err := r.cli.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			return 0, buf.String(), fmt.Errorf("exec inspect: %w", err)
		}
		if !ins.Running {
			return ins.ExitCode, buf.String(), nil
		}
		select {
		case <-ctx.Done():
			return 0, buf.String(), ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// find returns the ID of the running container of a Compose service.
func (r *Runner) find(ctx context.Context, project, service string) (string, error) {
	res, err := r.cli.ContainerList(ctx, client.ContainerListOptions{
		Filters: make(client.Filters).
			Add("label", "com.docker.compose.project="+project).
			Add("label", "com.docker.compose.service="+service).
			Add("status", "running"),
	})
	if err != nil {
		return "", fmt.Errorf("list containers: %w", err)
	}
	if len(res.Items) == 0 {
		return "", fmt.Errorf("no running container for %s/%s", project, service)
	}
	return res.Items[0].ID, nil
}

// capped keeps the first max bytes and counts that more was dropped.
type capped struct {
	b       bytes.Buffer
	max     int
	dropped bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.b.Len(); room > 0 {
		n := min(room, len(p))
		c.b.Write(p[:n])
		if n < len(p) {
			c.dropped = true
		}
	} else if len(p) > 0 {
		c.dropped = true
	}
	return len(p), nil // never fail: stdcopy must drain the stream
}

func (c *capped) String() string {
	if c.dropped {
		return c.b.String() + "\n[output truncated]"
	}
	return c.b.String()
}
