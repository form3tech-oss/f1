package dryrun_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/form3tech-oss/f1/v2/internal/dryrun"
	"github.com/form3tech-oss/f1/v2/internal/trigger/api"
)

func startTime() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func constant(n int) api.RateFunction {
	return func(time.Time) int { return n }
}

func collect(schedule []api.ScheduleStage, cfg dryrun.Config) (dryrun.Plan, []dryrun.Tick) {
	var ticks []dryrun.Tick
	plan := dryrun.Simulate(schedule, cfg, func(t dryrun.Tick) { ticks = append(ticks, t) })
	return plan, ticks
}

func TestSimulateStopsBeforeTheDeadlineLikeARun(t *testing.T) {
	t.Parallel()

	start := startTime()

	plan, ticks := collect(
		[]api.ScheduleStage{{IterationDuration: 100 * time.Millisecond, Rate: constant(10)}},
		dryrun.Config{Start: start, Duration: time.Second, StopBefore: 10 * time.Millisecond},
	)

	require.Len(t, ticks, 10)
	assert.Equal(t, 900*time.Millisecond, ticks[9].Elapsed)
	assert.Equal(t, uint64(100), plan.Total)
	assert.InDelta(t, 100.0, plan.PeakPerSecond, 0)
	assert.Equal(t, dryrun.StopMaxDuration, plan.StopReason)
	assert.Equal(t, time.Second, plan.Duration)
}

func TestSimulatePassesWallClockTimes(t *testing.T) {
	t.Parallel()

	start := startTime()

	var seen []time.Time
	rate := func(now time.Time) int {
		seen = append(seen, now)
		return 1
	}
	collect(
		[]api.ScheduleStage{{IterationDuration: time.Second, Rate: rate}},
		dryrun.Config{Start: start, Duration: 3 * time.Second},
	)

	assert.Equal(t, []time.Time{start, start.Add(time.Second), start.Add(2 * time.Second)}, seen)
}

func TestSimulateCapsAtMaxIterations(t *testing.T) {
	t.Parallel()

	start := startTime()

	plan, ticks := collect(
		[]api.ScheduleStage{{IterationDuration: time.Second, Rate: constant(10)}},
		dryrun.Config{Start: start, Duration: time.Minute, MaxIterations: 25},
	)

	require.Len(t, ticks, 3)
	assert.Equal(t, uint64(5), ticks[2].Iterations)
	assert.Equal(t, uint64(25), plan.Total)
	assert.Equal(t, dryrun.StopMaxIterations, plan.StopReason)
	assert.Equal(t, 2*time.Second, plan.Duration)
}

func TestSimulateStopsAtMaxIterationsOnlyWhenATickAsksForMore(t *testing.T) {
	t.Parallel()

	start := startTime()

	plan, ticks := collect(
		[]api.ScheduleStage{{IterationDuration: time.Second, Rate: constant(10)}},
		dryrun.Config{Start: start, Duration: 3 * time.Second, MaxIterations: 30},
	)

	require.Len(t, ticks, 3)
	assert.Equal(t, uint64(30), plan.Total)
	assert.Equal(t, dryrun.StopMaxDuration, plan.StopReason)
	assert.Equal(t, 3*time.Second, plan.Duration)

	plan, ticks = collect(
		[]api.ScheduleStage{{IterationDuration: time.Second, Rate: constant(10)}},
		dryrun.Config{Start: start, Duration: time.Minute, MaxIterations: 30},
	)

	require.Len(t, ticks, 4)
	assert.Equal(t, uint64(0), ticks[3].Iterations)
	assert.Equal(t, uint64(30), plan.Total)
	assert.Equal(t, dryrun.StopMaxIterations, plan.StopReason)
	assert.Equal(t, 3*time.Second, plan.Duration)
}

func TestSimulateRunsStagesInOrder(t *testing.T) {
	t.Parallel()

	start := startTime()

	plan, ticks := collect(
		[]api.ScheduleStage{
			{Duration: 2 * time.Second, IterationDuration: time.Second, Rate: constant(1)},
			{Duration: 3 * time.Second, Users: 4},
			{Duration: 2 * time.Second, IterationDuration: 500 * time.Millisecond, Rate: constant(3)},
		},
		dryrun.Config{Start: start, Duration: 7 * time.Second, DurationIsTrigger: true, Concurrency: 100},
	)

	elapsed := make([]time.Duration, 0, len(ticks))
	for _, tick := range ticks {
		elapsed = append(elapsed, tick.Elapsed)
	}
	assert.Equal(t, []time.Duration{
		0, time.Second,
		5 * time.Second, 5500 * time.Millisecond, 6 * time.Second, 6500 * time.Millisecond,
	}, elapsed)
	assert.Equal(t, uint64(14), plan.Total)
	assert.InDelta(t, 6.0, plan.PeakPerSecond, 0)
	assert.Equal(t, 5*time.Second, plan.PeakAt)
	assert.Equal(t, []dryrun.UsersStage{{Start: 2 * time.Second, End: 5 * time.Second, Users: 4}}, plan.Users)
	assert.Equal(t, dryrun.StopTrigger, plan.StopReason)
}

func TestSimulateStopsAStageBeforeItsDurationEnds(t *testing.T) {
	t.Parallel()

	start := startTime()

	plan, ticks := collect(
		[]api.ScheduleStage{
			{
				Duration: time.Second, IterationDuration: 10 * time.Millisecond, Rate: constant(1),
				StopBefore: 20 * time.Millisecond,
			},
			{Duration: time.Second, IterationDuration: time.Second, Rate: constant(5)},
		},
		dryrun.Config{Start: start, Duration: 2 * time.Second, DurationIsTrigger: true},
	)

	// the first stage starts no tick in its last 20ms, and the second still starts at 1s.
	require.Len(t, ticks, 99)
	assert.Equal(t, 970*time.Millisecond, ticks[97].Elapsed)
	assert.Equal(t, time.Second, ticks[98].Elapsed)
	assert.Equal(t, uint64(103), plan.Total)
}

func TestSimulateUsersDefaultToConcurrency(t *testing.T) {
	t.Parallel()

	start := startTime()

	plan, ticks := collect(
		[]api.ScheduleStage{{}},
		dryrun.Config{Start: start, Duration: 5 * time.Second, Concurrency: 7},
	)

	assert.Empty(t, ticks)
	assert.Equal(t, []dryrun.UsersStage{{End: 5 * time.Second, Users: 7}}, plan.Users)
}

func TestSimulateEndsWhenTheScheduleEndsBeforeTheDeadline(t *testing.T) {
	t.Parallel()

	start := startTime()

	// a file run whose earlier stages stage-start skipped keeps their duration as its own.
	plan, ticks := collect(
		[]api.ScheduleStage{{Duration: 3 * time.Second, IterationDuration: time.Second, Rate: constant(1)}},
		dryrun.Config{Start: start, Duration: 9 * time.Second, DurationIsTrigger: true, StopBefore: 10 * time.Millisecond},
	)

	require.Len(t, ticks, 3)
	assert.Equal(t, 3*time.Second, plan.Duration)
	assert.Equal(t, dryrun.StopTrigger, plan.StopReason)

	plan, _ = collect(nil, dryrun.Config{Start: start, Duration: 9 * time.Second, DurationIsTrigger: true})
	assert.Equal(t, time.Duration(0), plan.Duration)
}

func TestSimulateEndsStagesAtTheDeadline(t *testing.T) {
	t.Parallel()

	start := startTime()

	_, ticks := collect(
		[]api.ScheduleStage{
			{Duration: 2 * time.Second, IterationDuration: time.Second, Rate: constant(1)},
			{Duration: 2 * time.Second, IterationDuration: time.Second, Rate: constant(2)},
		},
		dryrun.Config{Start: start, Duration: 3 * time.Second},
	)

	require.Len(t, ticks, 3)
	assert.Equal(t, uint64(4), ticks[2].Cumulative)
}

func TestTable(t *testing.T) {
	t.Parallel()

	start := startTime()

	ramp := func(now time.Time) int { return int(now.Sub(start) / time.Second) }
	cfg := dryrun.Config{Start: start, Duration: 40 * time.Second}
	table := dryrun.NewTable(cfg.Duration)
	plan := dryrun.Simulate(
		[]api.ScheduleStage{{IterationDuration: time.Second, Rate: ramp}},
		cfg, table.Visit,
	)

	var out bytes.Buffer
	require.NoError(t, table.Write(&out, plan, "ramp", []string{"a note"}))

	assert.Equal(t, `dry run: ramp
runs for 40s (--max-duration) from 2026-01-02 03:04:05 UTC
starts 780 iterations, peak 39/s at 39s
a note

   elapsed      rate/s         total
        0s         0.5             1  ▁
        2s         2.5             6  ▁
        4s         4.5            15  ▁
        6s         6.5            28  ▂
        8s         8.5            45  ▂
       10s        10.5            66  ▃
       12s        12.5            91  ▃
       14s        14.5           120  ▄
       16s        16.5           153  ▄
       18s        18.5           190  ▄
       20s        20.5           231  ▅
       22s        22.5           276  ▅
       24s        24.5           325  ▆
       26s        26.5           378  ▆
       28s        28.5           435  ▆
       30s        30.5           496  ▇
       32s        32.5           561  ▇
       34s        34.5           630  █
       36s        36.5           703  █
       38s        38.5           780  █
`, out.String())
}

func TestTableRowsFollowARunThatStopsAtMaxIterations(t *testing.T) {
	t.Parallel()

	start := startTime()

	cfg := dryrun.Config{Start: start, Duration: time.Hour, MaxIterations: 400}
	table := dryrun.NewTable(cfg.Duration)
	plan := dryrun.Simulate(
		[]api.ScheduleStage{{IterationDuration: time.Second, Rate: constant(10)}},
		cfg, table.Visit,
	)

	var out bytes.Buffer
	require.NoError(t, table.Write(&out, plan, "constant", nil))

	assert.Contains(t, out.String(), "runs for 40s (--max-iterations reached)")
	assert.Contains(t, out.String(), "\n        2s          10            40  █\n")
	assert.Contains(t, out.String(), "\n       38s          10           400  █\n")
}

func TestTableRateCoversTheIntervalOfTheLastTick(t *testing.T) {
	t.Parallel()

	start := startTime()

	cfg := dryrun.Config{Start: start, Duration: 10 * time.Second, MaxIterations: 15}
	table := dryrun.NewTable(cfg.Duration)
	plan := dryrun.Simulate(
		[]api.ScheduleStage{{IterationDuration: 100 * time.Millisecond, Rate: constant(2)}},
		cfg, table.Visit,
	)

	var out bytes.Buffer
	require.NoError(t, table.Write(&out, plan, "constant", nil))

	// 15 iterations start in the 8 ticks from 0s to 0.7s, which cover 0.8s.
	assert.Contains(t, out.String(), "\n        0s        18.8            15  █\n")
}

func TestTableForUsersOnly(t *testing.T) {
	t.Parallel()

	start := startTime()

	cfg := dryrun.Config{Start: start, Duration: 90 * time.Second, Concurrency: 3}
	table := dryrun.NewTable(cfg.Duration)
	plan := dryrun.Simulate([]api.ScheduleStage{{}}, cfg, table.Visit)

	var out bytes.Buffer
	require.NoError(t, table.Write(&out, plan, "users", nil))

	assert.Equal(t, `dry run: users
runs for 1m30s (--max-duration) from 2026-01-02 03:04:05 UTC
3 concurrent users from 0s to 1m30s start iterations as fast as they finish: not counted
`, out.String())
}

func TestCSV(t *testing.T) {
	t.Parallel()

	start := startTime()

	var out bytes.Buffer
	csv := dryrun.NewCSV(&out)
	dryrun.Simulate(
		[]api.ScheduleStage{{IterationDuration: 500 * time.Millisecond, Rate: constant(2)}},
		dryrun.Config{Start: start, Duration: 1500 * time.Millisecond},
		csv.Visit,
	)

	require.NoError(t, csv.Err())
	assert.Equal(t, "elapsed_seconds,iterations,cumulative\n0,2,2\n0.5,2,4\n1,2,6\n", out.String())
}
