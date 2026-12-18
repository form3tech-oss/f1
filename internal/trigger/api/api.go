package api

import (
	"context"
	"time"

	"github.com/spf13/pflag"

	"github.com/form3tech-oss/f1/v2/internal/options"
	"github.com/form3tech-oss/f1/v2/internal/ui"
	"github.com/form3tech-oss/f1/v2/internal/workers"
)

type (
	WorkTriggerer func(ctx context.Context, output *ui.Output, workers *workers.PoolManager, options options.RunOptions)
	RateFunction  func(time.Time) int
)

type Parameter struct {
	Name        string
	Short       string
	Description string
	Default     string
}

type Builder struct {
	New               Constructor
	Flags             *pflag.FlagSet
	Name              string
	Description       string
	IgnoreCommonFlags bool
}

type Constructor func(*pflag.FlagSet) (*Trigger, error)

type Trigger struct {
	Trigger     WorkTriggerer
	Description string
	Options     Options
	Duration    time.Duration
	// Schedule describes when Trigger starts iterations, so a run can be previewed without
	// running it. Its rate functions are separate from Trigger's and leave out jitter.
	Schedule []ScheduleStage
}

// ScheduleStage is one part of a trigger's schedule.
type ScheduleStage struct {
	// Duration is how long the stage lasts. Zero means until the run ends.
	Duration time.Duration
	// IterationDuration is the interval between calls to Rate.
	IterationDuration time.Duration
	// Rate returns the number of iterations to start at each interval. It is nil for a
	// stage of concurrent users, whose rate depends on how long iterations take.
	Rate RateFunction
	// Jitter is the percentage by which the run varies each interval's iterations. Rate
	// leaves it out.
	Jitter float64
	// Users is the number of concurrent users in a users stage. Zero means --concurrency.
	Users int
	// StopBefore is how long before Duration ends the stage stops starting iterations, as a
	// file stage does so its last tick doesn't run into the next stage.
	StopBefore time.Duration
}

// Schedule returns a single-stage schedule that starts iterations at r's rate until the run
// ends. r must be calculated without jitter; jitter is the percentage the run uses.
func (r *Rates) Schedule(jitter float64) []ScheduleStage {
	return []ScheduleStage{{IterationDuration: r.IterationDuration, Rate: r.Rate, Jitter: jitter}}
}

type Options struct {
	Scenario                 string
	MaxDuration              time.Duration
	Concurrency              int
	MaxIterations            uint64
	MaxFailures              uint64
	MaxFailuresRate          int
	Verbose                  bool
	VerboseFail              bool
	IgnoreDropped            bool
	WaitForCompletionTimeout time.Duration
}

type Rates struct {
	Rate              RateFunction
	IterationDuration time.Duration
	Duration          time.Duration
}
