package stats

import "testing"

func seq(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(i + 1)
	}
	return out
}

func TestPercentileNearestRank(t *testing.T) {
	s := seq(100) // 1..100
	for _, c := range []struct {
		q    float64
		want float64
	}{{50, 50}, {90, 90}, {95, 95}, {99, 99}, {100, 100}, {1, 1}, {0.1, 1}} {
		if got := Percentile(s, c.q); got != c.want {
			t.Errorf("p%v = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestPercentileSmallSets(t *testing.T) {
	if got := Percentile(nil, 99); got != 0 {
		t.Fatalf("empty = %v, want 0", got)
	}
	if got := Percentile([]float64{7}, 99); got != 7 {
		t.Fatalf("single = %v, want 7", got)
	}
	// With 10 samples p99 is the max and p50 the 5th.
	s := seq(10)
	if Percentile(s, 99) != 10 || Percentile(s, 50) != 5 {
		t.Fatalf("p99=%v p50=%v", Percentile(s, 99), Percentile(s, 50))
	}
}

func TestSummarizeSortsACopy(t *testing.T) {
	in := []float64{300, 100, 200}
	got := Summarize(in)
	if in[0] != 300 {
		t.Fatalf("input was reordered: %v", in)
	}
	want := Summary{N: 3, Min: 100, Avg: 200, P50: 200, P90: 300, P95: 300, P99: 300, Max: 300}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if (Summarize(nil) != Summary{}) {
		t.Fatal("empty summary is not zero")
	}
}

func TestOutlierShowsInTailNotMedian(t *testing.T) {
	s := make([]float64, 100)
	for i := range s {
		s[i] = 100
	}
	s[99] = 5000
	got := Summarize(s)
	if got.P50 != 100 || got.P95 != 100 || got.P99 != 100 || got.Max != 5000 {
		t.Fatalf("%+v", got)
	}
	s[98] = 5000 // two slow requests out of 100 reach p99
	if got := Summarize(s); got.P99 != 5000 || got.P95 != 100 {
		t.Fatalf("%+v", got)
	}
}
