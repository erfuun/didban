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
	"io"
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
	r.mu.Lock()
	defer r.mu.Unlock()
	buf := &capped{max: maxOut}
	code, err = r.stream(ctx, project, service, argv, buf)
	return code, buf.String(), err
}

// Stream is Run for a long command: the output goes to out as it arrives
// instead of being collected. It does not take part in Run's serialization, so
// a long action never holds up the checks. out must not fail.
func (r *Runner) Stream(ctx context.Context, project, service string, argv []string, out io.Writer) (int, error) {
	return r.stream(ctx, project, service, argv, out)
}

func (r *Runner) stream(ctx context.Context, project, service string, argv []string, out io.Writer) (int, error) {
	if len(argv) == 0 {
		return 0, errors.New("exec: empty command")
	}
	id, err := r.find(ctx, project, service, true)
	if err != nil {
		return 0, err
	}
	created, err := r.cli.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStdout: true, AttachStderr: true, Cmd: argv,
	})
	if err != nil {
		return 0, fmt.Errorf("exec create: %w", err)
	}
	att, err := r.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, fmt.Errorf("exec start: %w", err)
	}
	defer att.Close()
	// Closing the connection on cancellation unblocks the read below.
	stop := context.AfterFunc(ctx, att.Close)
	defer stop()

	if _, err := stdcopy.StdCopy(out, out, att.Reader); err != nil && ctx.Err() == nil {
		return 0, fmt.Errorf("exec output: %w", err)
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	for {
		ins, err := r.cli.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			return 0, fmt.Errorf("exec inspect: %w", err)
		}
		if !ins.Running {
			return ins.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// restartGrace is how long Docker waits for a container to stop before it
// kills it.
const restartGrace = 30

// Restart restarts the container of project/service, whatever its state.
func (r *Runner) Restart(ctx context.Context, project, service string) error {
	id, err := r.find(ctx, project, service, false)
	if err != nil {
		return err
	}
	grace := restartGrace
	if _, err := r.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &grace}); err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	return nil
}

// find returns the ID of the container of a Compose service.
func (r *Runner) find(ctx context.Context, project, service string, runningOnly bool) (string, error) {
	f := make(client.Filters).
		Add("label", "com.docker.compose.project="+project).
		Add("label", "com.docker.compose.service="+service)
	if runningOnly {
		f.Add("status", "running")
	}
	res, err := r.cli.ContainerList(ctx, client.ContainerListOptions{All: !runningOnly, Filters: f})
	if err != nil {
		return "", fmt.Errorf("list containers: %w", err)
	}
	if len(res.Items) == 0 {
		if runningOnly {
			return "", fmt.Errorf("no running container for %s/%s", project, service)
		}
		return "", fmt.Errorf("no container for %s/%s", project, service)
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
