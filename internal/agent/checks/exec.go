package checks

import (
	"context"
	"fmt"
	"strings"

	"didban/internal/agentapi"
)

// Executor runs a command inside a Compose service container. Its only
// implementation is dockerexec.Runner, which exists in no noexec build.
type Executor interface {
	Run(ctx context.Context, project, service string, argv []string, maxOut int) (code int, out string, err error)
}

// ExecCheck runs argv in project/service. Exit code 0 is ok, any other code is
// a failure; the last line of output is the summary. argv is fixed at compile
// time and nothing from the hub or a request ever reaches it.
func ExecCheck(ex Executor, project, service string, argv []string) func(context.Context) Outcome {
	return func(ctx context.Context) Outcome {
		code, out, err := ex.Run(ctx, project, service, argv, agentapi.MaxCheckDetail)
		if err != nil {
			return Outcome{Status: agentapi.CheckFail, Summary: err.Error(), Detail: out}
		}
		last := lastLine(out)
		if code != 0 {
			return Outcome{Status: agentapi.CheckFail, Summary: fmt.Sprintf("exit %d: %s", code, last), Detail: out}
		}
		if last == "" {
			last = "exit 0"
		}
		return Outcome{Status: agentapi.CheckOK, Summary: last, Detail: out}
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
