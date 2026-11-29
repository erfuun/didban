// Package loki pushes log events to Loki and runs bounded queries against it.
package loki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxResponseBytes caps what the hub will read from one Loki answer.
const maxResponseBytes = 32 << 20

var errMalformedValue = errors.New("loki: decode response: malformed value")

// Result is one log line returned by a query.
type Result struct {
	Labels      Labels
	Time        time.Time
	Line        string
	Level       string
	Fingerprint string
}

// Querier runs LogQuery searches against Loki.
type Querier struct {
	base string
	hc   *http.Client
}

// NewQuerier returns a Querier for the Loki instance at baseURL.
func NewQuerier(baseURL string, hc *http.Client) *Querier {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Querier{base: strings.TrimRight(baseURL, "/"), hc: hc}
}

type queryResponse struct {
	Data struct {
		Result []struct {
			Stream map[string]string   `json:"stream"`
			Values [][]json.RawMessage `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// Query validates q, runs it and returns the lines sorted by time.
func (c *Querier) Query(ctx context.Context, q LogQuery) ([]Result, error) {
	expr, err := BuildLogQL(q)
	if err != nil {
		return nil, err
	}
	limit, _ := effectiveLimit(q.Limit)
	direction := "backward"
	if q.Forward {
		direction = "forward"
	}
	params := url.Values{}
	params.Set("query", expr)
	params.Set("start", strconv.FormatInt(q.From.UnixNano(), 10))
	params.Set("end", strconv.FormatInt(q.To.UnixNano(), 10))
	params.Set("limit", strconv.Itoa(limit))
	params.Set("direction", direction)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/loki/api/v1/query_range?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("loki: build request: %w", err)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("loki: query request failed: %w", stripURL(err))
	}
	defer resp.Body.Close()
	// The body is never echoed into errors: they can reach API callers.
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, fmt.Errorf("loki: query failed with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("loki: read response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("loki: response exceeds %d bytes", maxResponseBytes)
	}
	var parsed queryResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("loki: decode response: %w", err)
	}

	var out []Result
	for _, s := range parsed.Data.Result {
		lb := Labels{
			Host: s.Stream["host"], Project: s.Stream["project"], Service: s.Stream["service"],
			Container: s.Stream["container"], Source: s.Stream["source"],
		}
		for _, v := range s.Values {
			var ns, line string
			if len(v) < 2 || json.Unmarshal(v[0], &ns) != nil || json.Unmarshal(v[1], &line) != nil {
				return nil, errMalformedValue
			}
			n, err := strconv.ParseInt(ns, 10, 64)
			if err != nil {
				return nil, errMalformedValue
			}
			out = append(out, Result{
				Labels: lb, Time: time.Unix(0, n).UTC(), Line: line,
				Level: s.Stream["level"], Fingerprint: s.Stream["fingerprint"],
			})
		}
	}
	sortResults(out, q.Forward)
	return out, nil
}
