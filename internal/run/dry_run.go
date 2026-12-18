package run

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/form3tech-oss/f1/v2/internal/dryrun"
	"github.com/form3tech-oss/f1/v2/internal/trigger/api"
)

const (
	flagDryRun  = "dry-run"
	dryRunTable = "table"
	dryRunCSV   = "csv"
)

type dryRunConfig struct {
	maxDuration   time.Duration
	maxIterations uint64
	concurrency   int
}

// checkDryRunFormat rejects formats other than table and csv.
func checkDryRunFormat(format string) error {
	if format != dryRunTable && format != dryRunCSV {
		return fmt.Errorf("--%s must be %s or %s, not %q", flagDryRun, dryRunTable, dryRunCSV, format)
	}
	return nil
}

// maxDryRunTicks bounds the intervals a preview steps through, so a tiny interval over a long
// run, such as 1/µs for an hour, fails at once instead of spinning for minutes.
const maxDryRunTicks = 100_000_000

// scheduleTicks returns at most how many intervals the preview of schedule steps through in
// duration.
func scheduleTicks(schedule []api.ScheduleStage, duration time.Duration) int64 {
	ticks := int64(0)
	stageStart := time.Duration(0)
	for _, stage := range schedule {
		if stageStart >= duration {
			break
		}
		span := duration - stageStart
		if stage.Duration > 0 && stage.Duration < span {
			span = stage.Duration
		}
		if stage.Rate != nil && stage.IterationDuration > 0 {
			ticks += int64(span/stage.IterationDuration) + 1
		}
		if stage.Duration == 0 {
			break
		}
		stageStart += stage.Duration
	}
	return ticks
}

// jitterNote says how much jitter the preview leaves out, if any.
func jitterNote(schedule []api.ScheduleStage) []string {
	jitter := 0.0
	for _, stage := range schedule {
		jitter = max(jitter, stage.Jitter)
	}
	if jitter == 0 {
		return nil
	}
	return []string{fmt.Sprintf("jitter varies each interval by up to %s%% at run time: not shown",
		strconv.FormatFloat(jitter, 'f', -1, 64))}
}

// dryRun prints the iterations trig would start, in the given format, without running anything.
func dryRun(w io.Writer, trig *api.Trigger, format string, cfg dryRunConfig) error {
	if trig.Schedule == nil {
		return fmt.Errorf("this trigger can't be previewed with --%s", flagDryRun)
	}

	simCfg := dryrun.Config{
		Start:         time.Now(),
		Duration:      cfg.maxDuration,
		StopBefore:    nextIterationWindow,
		MaxIterations: cfg.maxIterations,
		Concurrency:   cfg.concurrency,
	}
	if trig.Duration > 0 && trig.Duration < cfg.maxDuration {
		simCfg.Duration = trig.Duration
		simCfg.DurationIsTrigger = true
	}

	if ticks := scheduleTicks(trig.Schedule, simCfg.Duration); ticks > maxDryRunTicks {
		return fmt.Errorf("--%s would step through %d intervals, more than the %d it allows: "+
			"shorten the run or lengthen its interval", flagDryRun, ticks, maxDryRunTicks)
	}

	if format == dryRunCSV {
		// a CSV can have millions of rows: buffer them rather than write each one
		buffered := bufio.NewWriter(w)
		out := dryrun.NewCSV(buffered)
		dryrun.Simulate(trig.Schedule, simCfg, out.Visit)
		if err := out.Err(); err != nil {
			return fmt.Errorf("writing dry run: %w", err)
		}
		if err := buffered.Flush(); err != nil {
			return fmt.Errorf("writing dry run: %w", err)
		}
		return nil
	}

	table := dryrun.NewTable(simCfg.Duration)
	plan := dryrun.Simulate(trig.Schedule, simCfg, table.Visit)
	if err := table.Write(w, plan, trig.Description, jitterNote(trig.Schedule)); err != nil {
		return fmt.Errorf("writing dry run: %w", err)
	}
	return nil
}
