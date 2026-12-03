// Package stats computes the figures the performance views show: percentiles
// and a summary of a set of samples.
package stats

import (
	"math"
	"slices"
)

// Summary describes a set of samples. N is the sample count; every other
// field is 0 when N is 0.
type Summary struct {
	N   int     `json:"n"`
	Min float64 `json:"min"`
	Avg float64 `json:"avg"`
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}

// Percentile returns the q-th percentile (0 < q <= 100) of an ascending
// slice by the nearest-rank method: the smallest sample such that at least q
// percent of the samples are at or below it. The result is always a value that
// was actually observed, which is what a latency percentile should be: a p99 of
// 840 ms means a real request took 840 ms. It is 0 for an empty slice.
func Percentile(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	rank := int(math.Ceil(q / 100 * float64(n)))
	return sorted[min(max(rank, 1), n)-1]
}

// Summarize computes a Summary. It does not modify values.
func Summarize(values []float64) Summary {
	if len(values) == 0 {
		return Summary{}
	}
	s := slices.Clone(values)
	slices.Sort(s)
	var sum float64
	for _, v := range s {
		sum += v
	}
	return Summary{
		N:   len(s),
		Min: s[0],
		Avg: sum / float64(len(s)),
		P50: Percentile(s, 50),
		P90: Percentile(s, 90),
		P95: Percentile(s, 95),
		P99: Percentile(s, 99),
		Max: s[len(s)-1],
	}
}
