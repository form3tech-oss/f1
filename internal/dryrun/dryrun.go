// Package dryrun previews the iterations a trigger would start, without running a scenario.
package dryrun

import (
	"time"

	"github.com/form3tech-oss/f1/v2/internal/trigger/api"
)

// StopReason says why a previewed run ends.
type StopReason string

const (
	StopMaxDuration   StopReason = "max-duration"
	StopTrigger       StopReason = "trigger"
	StopMaxIterations StopReason = "max-iterations"
)

// Tick is one interval at which iterations start.
type Tick struct {
	Elapsed    time.Duration
	Interval   time.Duration
	Iterations uint64
	Cumulative uint64
}

// UsersStage is a part of the run where concurrent users start iterations as fast as they finish.
type UsersStage struct {
	Start time.Duration
	End   time.Duration
	Users int
}

// Plan sums up a previewed run.
type Plan struct {
	Start         time.Time
	Duration      time.Duration
	StopReason    StopReason
	Total         uint64
	PeakPerSecond float64
	PeakAt        time.Duration
	Users         []UsersStage
}

// Config holds the run limits that shape a preview.
type Config struct {
	// Start is the wall-clock time the run would start at. Some triggers depend on it.
	Start time.Time
	// Duration is how long iterations may start for: the run's --max-duration, or the
	// trigger's own duration when shorter.
	Duration time.Duration
	// DurationIsTrigger is true when Duration comes from the trigger rather than --max-duration.
	DurationIsTrigger bool
	// StopBefore mirrors how the run stops triggering slightly before its duration ends.
	StopBefore time.Duration
	// MaxIterations stops the run once that many iterations have started. Zero means no limit.
	MaxIterations uint64
	// Concurrency is the number of users in a users stage that doesn't set its own.
	Concurrency int
}

// Simulate calls each stage's rate function at the times the run would, in order, and passes
// every tick to visit. It never runs a scenario.
func Simulate(schedule []api.ScheduleStage, cfg Config, visit func(Tick)) Plan {
	plan := Plan{Start: cfg.Start, Duration: cfg.Duration, StopReason: StopMaxDuration}
	if cfg.DurationIsTrigger {
		plan.StopReason = StopTrigger
	}

	deadline := cfg.Duration - cfg.StopBefore
	peak := peakTracker{}
	stageStart := time.Duration(0)
	// scheduleEnded is true when every stage ends before the deadline.
	scheduleEnded := true

	for _, stage := range schedule {
		if stageStart >= deadline {
			scheduleEnded = false
			break
		}
		stageEnd := deadline
		if stage.Duration > 0 && stageStart+stage.Duration < deadline {
			stageEnd = stageStart + stage.Duration
		}

		if stage.Rate == nil {
			users := stage.Users
			if users == 0 {
				users = cfg.Concurrency
			}
			plan.Users = append(plan.Users, UsersStage{Start: stageStart, End: stageEnd, Users: users})
		} else if simulateStage(stage, stageStart, tickEnd(stage, stageStart, stageEnd), cfg, &plan, &peak, visit) {
			plan.StopReason = StopMaxIterations
			scheduleEnded = false
			break
		}

		if stage.Duration == 0 {
			scheduleEnded = false
			break
		}
		stageStart += stage.Duration
	}

	// the run ends when the trigger returns, so a schedule that ends before the deadline, such
	// as a file whose earlier stages stage-start skips, ends the run early.
	if scheduleEnded && stageStart < deadline {
		plan.Duration = stageStart
		plan.StopReason = StopTrigger
	}

	plan.PeakPerSecond, plan.PeakAt = peak.result()
	return plan
}

// tickEnd returns when a stage stops starting iterations: stageEnd, or earlier when the
// stage stops StopBefore its duration ends.
func tickEnd(stage api.ScheduleStage, stageStart, stageEnd time.Duration) time.Duration {
	if stage.Duration > 0 && stage.StopBefore > 0 {
		return min(stageEnd, stageStart+stage.Duration-stage.StopBefore)
	}
	return stageEnd
}

// simulateStage returns true when the run reaches --max-iterations.
func simulateStage(
	stage api.ScheduleStage,
	start, end time.Duration,
	cfg Config,
	plan *Plan,
	peak *peakTracker,
	visit func(Tick),
) bool {
	for elapsed := start; elapsed < end; elapsed += stage.IterationDuration {
		var iterations uint64
		if rate := stage.Rate(cfg.Start.Add(elapsed)); rate > 0 {
			iterations = uint64(rate)
		}

		// like the run, stop only when a tick asks for more iterations than remain: a run
		// that starts exactly --max-iterations goes on until its duration ends.
		limitReached := false
		if cfg.MaxIterations > 0 && plan.Total+iterations > cfg.MaxIterations {
			iterations = cfg.MaxIterations - plan.Total
			limitReached = true
		}

		plan.Total += iterations
		peak.add(elapsed, stage.IterationDuration, iterations)
		visit(Tick{
			Elapsed:    elapsed,
			Interval:   stage.IterationDuration,
			Iterations: iterations,
			Cumulative: plan.Total,
		})

		if limitReached {
			plan.Duration = elapsed
			return true
		}
	}
	return false
}

// peakTracker finds the busiest second. Ticks of a second or longer count at their average rate.
type peakTracker struct {
	second    time.Duration
	secondSum uint64
	peak      float64
	peakAt    time.Duration
}

func (p *peakTracker) add(elapsed, interval time.Duration, iterations uint64) {
	if interval >= time.Second {
		p.flush()
		p.consider(float64(iterations)/interval.Seconds(), elapsed)
		return
	}

	second := elapsed.Truncate(time.Second)
	if second != p.second {
		p.flush()
		p.second = second
	}
	p.secondSum += iterations
}

func (p *peakTracker) flush() {
	p.consider(float64(p.secondSum), p.second)
	p.secondSum = 0
}

func (p *peakTracker) consider(rate float64, at time.Duration) {
	if rate > p.peak {
		p.peak = rate
		p.peakAt = at
	}
}

func (p *peakTracker) result() (float64, time.Duration) {
	p.flush()
	return p.peak, p.peakAt
}
