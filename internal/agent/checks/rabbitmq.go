package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	"didban/internal/agentapi"
)

const (
	queueWarnDepth = 1000
	queueFailDepth = 10000
	maxRabbitBody  = 1 << 20
)

// RabbitProbe reads queue depth and consumers from the RabbitMQ management
// API with a read-only monitoring account.
type RabbitProbe struct {
	URL          string
	User         string
	PasswordFile string
	Client       *http.Client // nil means http.DefaultClient
}

type rabbitQueue struct {
	Name      string `json:"name"`
	Messages  int64  `json:"messages"`
	Consumers int64  `json:"consumers"`
}

// ignoredQueue reports queues that Celery creates per worker or per monitor
// and drops with them: they say nothing about the work queues.
func ignoredQueue(name string) bool {
	return strings.HasSuffix(name, ".pidbox") || strings.HasPrefix(name, "celeryev.")
}

// Check runs the probe once. The password is read on every run so a rotated
// file takes effect without a restart, and it never appears in a result.
func (p RabbitProbe) Check(ctx context.Context) Outcome {
	pw, err := os.ReadFile(p.PasswordFile)
	if err != nil {
		return Outcome{Status: agentapi.CheckFail, Summary: "cannot read the RabbitMQ password file"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(p.URL, "/")+"/api/queues?columns=name,messages,consumers", nil)
	if err != nil {
		return Outcome{Status: agentapi.CheckFail, Summary: "bad RabbitMQ URL"}
	}
	req.SetBasicAuth(p.User, strings.TrimSpace(string(pw)))
	client := p.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return Outcome{Status: agentapi.CheckFail, Summary: "management API unreachable: " + shortErr(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxProbeBody))
		return Outcome{Status: agentapi.CheckFail, Summary: fmt.Sprintf("management API answered HTTP %d", resp.StatusCode)}
	}
	var qs []rabbitQueue
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRabbitBody)).Decode(&qs); err != nil {
		return Outcome{Status: agentapi.CheckFail, Summary: "unreadable management API response"}
	}
	return judgeQueues(qs)
}

func judgeQueues(all []rabbitQueue) Outcome {
	var qs []rabbitQueue
	for _, q := range all {
		if !ignoredQueue(q.Name) {
			qs = append(qs, q)
		}
	}
	sort.Slice(qs, func(i, j int) bool { return qs[i].Name < qs[j].Name })

	status := agentapi.CheckOK
	raise := func(s string) {
		if s == agentapi.CheckFail || status == agentapi.CheckOK {
			status = s
		}
	}
	var total int64
	var detail, problems []string
	for _, q := range qs {
		total += q.Messages
		detail = append(detail, fmt.Sprintf("%s: %d messages, %d consumers", q.Name, q.Messages, q.Consumers))
		switch {
		case q.Consumers == 0 && q.Messages > 0:
			raise(agentapi.CheckFail)
			problems = append(problems, fmt.Sprintf("%s has %d waiting and no consumers", q.Name, q.Messages))
		case q.Consumers == 0:
			raise(agentapi.CheckWarn)
			problems = append(problems, q.Name+" has no consumers")
		case q.Messages >= queueFailDepth:
			raise(agentapi.CheckFail)
			problems = append(problems, fmt.Sprintf("%s has %d waiting", q.Name, q.Messages))
		case q.Messages >= queueWarnDepth:
			raise(agentapi.CheckWarn)
			problems = append(problems, fmt.Sprintf("%s has %d waiting", q.Name, q.Messages))
		}
	}
	summary := fmt.Sprintf("%d queues, %d messages waiting", len(qs), total)
	if len(qs) == 0 {
		raise(agentapi.CheckWarn)
		summary = "no queues found"
	}
	if len(problems) > 0 {
		summary = strings.Join(problems, "; ")
	}
	return Outcome{
		Status: status, Summary: summary, Detail: strings.Join(detail, "\n"),
		Metrics: map[string]float64{"queues": float64(len(qs)), "messages": float64(total)},
	}
}
