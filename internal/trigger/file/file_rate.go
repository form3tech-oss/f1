package file

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/pflag"

	"github.com/form3tech-oss/f1/v2/internal/trigger/api"
	"github.com/form3tech-oss/f1/v2/internal/ui"
)

type RunnableStages struct {
	Scenario                 string
	Stages                   []runnableStage
	stagesTotalDuration      time.Duration
	MaxDuration              time.Duration
	Concurrency              int
	MaxIterations            uint64
	maxFailures              uint64
	maxFailuresRate          int
	IgnoreDropped            bool
	WaitForCompletionTimeout time.Duration
}

type runnableStage struct {
	Rate              api.RateFunction
	PreviewRate       api.RateFunction
	Jitter            float64
	Params            map[string]string
	StageDuration     time.Duration
	IterationDuration time.Duration
	UsersConcurrency  int
}

func Rate(output *ui.Output) api.Builder {
	flags := pflag.NewFlagSet("file", pflag.ContinueOnError)

	return api.Builder{
		Name:        "file <filename>",
		Description: "triggers test iterations from a yaml config file",
		Flags:       flags,
		New: func(flags *pflag.FlagSet) (*api.Trigger, error) {
			filename := flags.Arg(0)
			fileContent, err := readFile(filename, output)
			if err != nil {
				return nil, err
			}
			runnableStages, err := ParseConfigFile(*fileContent, time.Now())
			if err != nil {
				return nil, err
			}

			return &api.Trigger{
				Trigger:     newStagesWorker(runnableStages.Stages),
				Schedule:    newSchedule(runnableStages.Stages),
				Description: fmt.Sprintf("%d different stages", len(runnableStages.Stages)),
				Duration:    runnableStages.stagesTotalDuration,
				Options: api.Options{
					Scenario:                 runnableStages.Scenario,
					MaxDuration:              runnableStages.MaxDuration,
					Concurrency:              runnableStages.Concurrency,
					MaxIterations:            runnableStages.MaxIterations,
					MaxFailures:              runnableStages.maxFailures,
					MaxFailuresRate:          runnableStages.maxFailuresRate,
					IgnoreDropped:            runnableStages.IgnoreDropped,
					WaitForCompletionTimeout: runnableStages.WaitForCompletionTimeout,
				},
			}, nil
		},
		IgnoreCommonFlags: true,
	}
}

func readFile(filename string, output *ui.Output) (*[]byte, error) {
	file, err := os.Open(filepath.Clean(filename))
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer func() {
		if err = file.Close(); err != nil {
			output.Display(ui.ErrorMessage{
				Message: "unable to close the config file",
				Error:   err,
			})
		}
	}()

	fileContent, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}

	return &fileContent, nil
}

func newSchedule(stages []runnableStage) []api.ScheduleStage {
	schedule := make([]api.ScheduleStage, 0, len(stages))
	for _, stage := range stages {
		// the run ends each stage safeDurationBeforeNextStage early, so it skips a stage no
		// longer than that. In a schedule a zero duration means until the run ends, so leave
		// such stages out.
		if stage.StageDuration <= safeDurationBeforeNextStage {
			continue
		}
		schedule = append(schedule, api.ScheduleStage{
			Duration:          stage.StageDuration,
			IterationDuration: stage.IterationDuration,
			Rate:              stage.PreviewRate,
			Jitter:            stage.Jitter,
			Users:             stage.UsersConcurrency,
			StopBefore:        safeDurationBeforeNextStage,
		})
	}
	return schedule
}
