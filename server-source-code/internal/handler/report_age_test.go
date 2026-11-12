package handler

import (
	"math"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestReportCollectionTimeFailsSafe(t *testing.T) {
	ms := func(v int) *int { return &v }
	for _, tc := range []struct {
		name string
		secs float64
		ms   *int
		want time.Duration
	}{
		{"seconds", 2.5, nil, 2500 * time.Millisecond},
		{"two hours clamps to one", 7200, nil, time.Hour},
		{"huge float", 1e300, nil, time.Hour},
		{"infinity", math.Inf(1), nil, time.Hour},
		{"negative infinity", math.Inf(-1), nil, time.Hour},
		{"not a number", math.NaN(), nil, time.Hour},
		{"negative without agent ms", -5, nil, time.Hour},
		{"negative with agent ms", -5, ms(1500), time.Hour},
		{"missing", 0, nil, 0},
		{"agent ms", 0, ms(1500), 1500 * time.Millisecond},
		{"negative agent ms", 0, ms(-1), time.Hour},
		{"agent ms over an hour", 0, ms(2 * 60 * 60 * 1000), time.Hour},
		{"agent ms at int limit", 0, ms(math.MaxInt), time.Hour},
		{"agent ms at negative int limit", 0, ms(math.MinInt), time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := reportCollectionTime(&store.ReportPayload{ExecutionTime: tc.secs, AgentExecutionMs: tc.ms})
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReportAgeAddsTimeSinceArrival(t *testing.T) {
	got := reportAge(time.Now().Add(-3*time.Second), &store.ReportPayload{ExecutionTime: 7200})
	if got < time.Hour+3*time.Second || got > time.Hour+4*time.Second {
		t.Fatalf("reportAge = %v, want about 1h3s", got)
	}
}
