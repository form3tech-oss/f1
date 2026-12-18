package file

import (
	"errors"
	"fmt"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/form3tech-oss/f1/v2/internal/trigger/api"
	"github.com/form3tech-oss/f1/v2/internal/trigger/constant"
	"github.com/form3tech-oss/f1/v2/internal/trigger/gaussian"
	"github.com/form3tech-oss/f1/v2/internal/trigger/ramp"
	"github.com/form3tech-oss/f1/v2/internal/trigger/staged"
)

type ConfigFile struct {
	Scenario *string  `yaml:"scenario"`
	Default  Stage    `yaml:"default"`
	Limits   Limits   `yaml:"limits"`
	Schedule Schedule `yaml:"schedule"`
	Stages   []Stage  `yaml:"stages"`
}

type Schedule struct {
	StageStart *time.Time `yaml:"stage-start"`
}

type Limits struct {
	MaxDuration              *time.Duration `yaml:"max-duration"`
	Concurrency              *int           `yaml:"concurrency"`
	MaxIterations            *uint64        `yaml:"max-iterations"`
	MaxFailures              *uint64        `yaml:"max-failures"`
	MaxFailuresRate          *int           `yaml:"max-failures-rate"`
	IgnoreDropped            *bool          `yaml:"ignore-dropped"`
	WaitForCompletionTimeout *time.Duration `yaml:"wait-for-completion-timeout"`
}

type Stage struct {
	Mode               *string            `yaml:"mode"`
	StartRate          *string            `yaml:"start-rate"`
	EndRate            *string            `yaml:"end-rate"`
	Rate               *string            `yaml:"rate"`
	Distribution       *string            `yaml:"distribution"`
	Weights            *string            `yaml:"weights"`
	Stages             *string            `yaml:"stages"`
	Concurrency        *int               `yaml:"concurrency"`
	Jitter             *float64           `yaml:"jitter"`
	Volume             *float64           `yaml:"volume"`
	Duration           *time.Duration     `yaml:"duration"`
	IterationFrequency *time.Duration     `yaml:"iteration-frequency"`
	Repeat             *time.Duration     `yaml:"repeat"`
	Peak               *time.Duration     `yaml:"peak"`
	StandardDeviation  *time.Duration     `yaml:"standard-deviation"`
	Parameters         *map[string]string `yaml:"parameters"`
}

func ParseConfigFile(fileContent []byte, now time.Time) (*RunnableStages, error) {
	configFile := ConfigFile{}
	err := yaml.Unmarshal(fileContent, &configFile)
	if err != nil {
		return nil, fmt.Errorf("parsing config file as yaml: %w", err)
	}
	validatedConfigFile, err := configFile.validateCommonFields()
	if err != nil {
		return nil, err
	}

	var stages []runnableStage
	stagesTotalDuration := 0 * time.Second
	for idx, stageConfig := range validatedConfigFile.Stages {
		validatedStage, err := stageConfig.validateCommonFieldsOfStage(idx, validatedConfigFile.Default)
		if err != nil {
			return nil, err
		}
		stagesTotalDuration += *validatedStage.Duration

		stageStart := validatedConfigFile.Schedule.StageStart
		if stageStart == nil || stageStart.Add(stagesTotalDuration).After(now) {
			parsedStage, err := validatedStage.parseStage(idx, validatedConfigFile.Default)
			if err != nil {
				return nil, err
			}
			stages = append(stages, *parsedStage)
		}
	}

	return &RunnableStages{
		Scenario:                 *validatedConfigFile.Scenario,
		Stages:                   stages,
		stagesTotalDuration:      stagesTotalDuration,
		MaxDuration:              *validatedConfigFile.Limits.MaxDuration,
		Concurrency:              *validatedConfigFile.Limits.Concurrency,
		MaxIterations:            *validatedConfigFile.Limits.MaxIterations,
		maxFailures:              *validatedConfigFile.Limits.MaxFailures,
		maxFailuresRate:          *validatedConfigFile.Limits.MaxFailuresRate,
		IgnoreDropped:            *validatedConfigFile.Limits.IgnoreDropped,
		WaitForCompletionTimeout: *validatedConfigFile.Limits.WaitForCompletionTimeout,
	}, nil
}

func (s *Stage) parseStage(stageIdx int, defaults Stage) (*runnableStage, error) {
	switch *s.Mode {
	case "constant":
		validatedConstantStage, err := s.validateConstantStage(stageIdx, defaults)
		if err != nil {
			return nil, fmt.Errorf("validating constant stage: %w", err)
		}
		return newRateStage(*validatedConstantStage.Jitter, func(jitter float64) (*api.Rates, error) {
			rates, err := constant.CalculateConstantRate(
				jitter,
				*validatedConstantStage.Rate,
				*validatedConstantStage.Distribution,
			)
			if err != nil {
				return nil, fmt.Errorf("calculating constant rate: %w", err)
			}
			return rates, nil
		}, *validatedConstantStage.Duration, *validatedConstantStage.Parameters)
	case "ramp":
		validatedRampStage, err := s.validateRampStage(stageIdx, defaults)
		if err != nil {
			return nil, fmt.Errorf("validating ramp stage: %w", err)
		}
		return newRateStage(*validatedRampStage.Jitter, func(jitter float64) (*api.Rates, error) {
			rates, err := ramp.CalculateRampRate(
				*validatedRampStage.StartRate,
				*validatedRampStage.EndRate,
				*validatedRampStage.Distribution,
				*validatedRampStage.Duration,
				jitter,
			)
			if err != nil {
				return nil, fmt.Errorf("calculating ramp rate: %w", err)
			}
			return rates, nil
		}, *validatedRampStage.Duration, *validatedRampStage.Parameters)
	case "staged":
		validatedStagedStage, err := s.validateStagedStage(stageIdx, defaults)
		if err != nil {
			return nil, fmt.Errorf("validating staged stage: %w", err)
		}
		return newRateStage(*validatedStagedStage.Jitter, func(jitter float64) (*api.Rates, error) {
			rates, err := staged.CalculateStagedRate(
				jitter,
				*validatedStagedStage.IterationFrequency,
				*validatedStagedStage.Stages,
				*validatedStagedStage.Distribution,
				nil,
			)
			if err != nil {
				return nil, fmt.Errorf("calculating staged rate: %w", err)
			}
			return rates, nil
		}, *validatedStagedStage.Duration, *validatedStagedStage.Parameters)
	case "gaussian":
		validatedGaussianStage, err := s.validateGaussianStage(stageIdx, defaults)
		if err != nil {
			return nil, fmt.Errorf("validating gaussian stage: %w", err)
		}
		return newRateStage(*validatedGaussianStage.Jitter, func(jitter float64) (*api.Rates, error) {
			rates, err := gaussian.CalculateGaussianRate(
				*validatedGaussianStage.Volume, jitter, *validatedGaussianStage.Repeat,
				*validatedGaussianStage.IterationFrequency, *validatedGaussianStage.Peak,
				*validatedGaussianStage.StandardDeviation,
				*validatedGaussianStage.Weights, *validatedGaussianStage.Distribution,
			)
			if err != nil {
				return nil, fmt.Errorf("calculating gaussian rate: %w", err)
			}
			return rates, nil
		}, *validatedGaussianStage.Duration, *validatedGaussianStage.Parameters)
	case "users":
		validatedUsersStage, err := s.validateUsersStage(stageIdx, defaults)
		if err != nil {
			return nil, err
		}
		return &runnableStage{
			StageDuration:    *validatedUsersStage.Duration,
			Params:           *validatedUsersStage.Parameters,
			UsersConcurrency: *validatedUsersStage.Concurrency,
		}, nil
	default:
		return nil, fmt.Errorf("invalid stage mode at stage %d", stageIdx)
	}
}

func (c *ConfigFile) validateCommonFields() (*ConfigFile, error) {
	if c.Scenario == nil {
		return nil, errors.New("missing scenario")
	}
	if c.Limits.MaxDuration == nil {
		return nil, errors.New("missing max-duration")
	}
	if c.Limits.Concurrency == nil {
		return nil, errors.New("missing limits.concurrency")
	}
	if *c.Limits.Concurrency < 1 {
		return nil, fmt.Errorf("limits.concurrency %d can't be less than 1", *c.Limits.Concurrency)
	}
	if c.Limits.MaxIterations == nil {
		return nil, errors.New("missing max-iterations")
	}
	if c.Limits.IgnoreDropped == nil {
		return nil, errors.New("missing ignore-dropped")
	}
	if len(c.Stages) == 0 {
		return nil, errors.New("missing stages")
	}

	if c.Limits.MaxFailures == nil {
		maxFailures := uint64(0)
		c.Limits.MaxFailures = &maxFailures
	}
	if c.Limits.MaxFailuresRate == nil {
		maxFailuresRate := 0
		c.Limits.MaxFailuresRate = &maxFailuresRate
	}
	if c.Limits.WaitForCompletionTimeout == nil {
		waitForCompletionTimeout := 10 * time.Second
		c.Limits.WaitForCompletionTimeout = &waitForCompletionTimeout
	}
	if c.Default.Concurrency == nil {
		c.Default.Concurrency = c.Limits.Concurrency
	}
	if c.Default.Jitter == nil {
		c.Default.Jitter = new(float64)
	}

	return c, nil
}

func (s *Stage) validateCommonFieldsOfStage(idx int, defaults Stage) (*Stage, error) {
	if s.Duration == nil {
		if defaults.Duration == nil {
			return nil, fmt.Errorf("missing duration at stage %d", idx)
		}
		s.Duration = defaults.Duration
	}
	if s.Mode == nil {
		if defaults.Mode == nil {
			return nil, fmt.Errorf("missing stage mode at stage %d", idx)
		}
		s.Mode = defaults.Mode
	}

	return s, nil
}

func (s *Stage) validateConstantStage(idx int, defaults Stage) (*Stage, error) {
	if s.Rate == nil {
		if defaults.Rate == nil {
			return nil, fmt.Errorf("missing rate at stage %d", idx)
		}
		s.Rate = defaults.Rate
	}
	if s.Distribution == nil {
		if defaults.Distribution == nil {
			return nil, fmt.Errorf("missing distribution at stage %d", idx)
		}
		s.Distribution = defaults.Distribution
	}
	if s.Jitter == nil {
		s.Jitter = defaults.Jitter
	}
	if s.Parameters == nil {
		if defaults.Parameters == nil {
			s.Parameters = &map[string]string{}
		} else {
			s.Parameters = defaults.Parameters
		}
	}

	return s, nil
}

func (s *Stage) validateRampStage(idx int, defaults Stage) (*Stage, error) {
	if s.StartRate == nil {
		if defaults.StartRate == nil {
			return nil, fmt.Errorf("missing start-rate at stage %d", idx)
		}
		s.StartRate = defaults.StartRate
	}
	if s.EndRate == nil {
		if defaults.EndRate == nil {
			return nil, fmt.Errorf("missing end-rate at stage %d", idx)
		}
		s.EndRate = defaults.EndRate
	}
	if s.Distribution == nil {
		if defaults.Distribution == nil {
			return nil, fmt.Errorf("missing distribution at stage %d", idx)
		}
		s.Distribution = defaults.Distribution
	}
	if s.Jitter == nil {
		s.Jitter = defaults.Jitter
	}
	if s.Parameters == nil {
		if defaults.Parameters == nil {
			s.Parameters = &map[string]string{}
		} else {
			s.Parameters = defaults.Parameters
		}
	}

	return s, nil
}

func (s *Stage) validateStagedStage(idx int, defaults Stage) (*Stage, error) {
	if s.Stages == nil {
		if defaults.Stages == nil {
			return nil, fmt.Errorf("missing stages at stage %d", idx)
		}
		s.Stages = defaults.Stages
	}
	if s.IterationFrequency == nil {
		if defaults.IterationFrequency == nil {
			return nil, fmt.Errorf("missing iteration-frequency at stage %d", idx)
		}
		s.IterationFrequency = defaults.IterationFrequency
	}
	if *s.IterationFrequency <= 0 {
		return nil, fmt.Errorf("iteration-frequency %s must be positive at stage %d", *s.IterationFrequency, idx)
	}
	if s.Distribution == nil {
		if defaults.Distribution == nil {
			return nil, fmt.Errorf("missing distribution at stage %d", idx)
		}
		s.Distribution = defaults.Distribution
	}
	if s.Jitter == nil {
		s.Jitter = defaults.Jitter
	}
	if s.Parameters == nil {
		if defaults.Parameters == nil {
			s.Parameters = &map[string]string{}
		} else {
			s.Parameters = defaults.Parameters
		}
	}

	return s, nil
}

func (s *Stage) validateGaussianStage(idx int, defaults Stage) (*Stage, error) {
	if s.Volume == nil {
		if defaults.Volume == nil {
			return nil, fmt.Errorf("missing volume at stage %d", idx)
		}
		s.Volume = defaults.Volume
	}
	if s.Repeat == nil {
		if defaults.Repeat == nil {
			return nil, fmt.Errorf("missing repeat at stage %d", idx)
		}
		s.Repeat = defaults.Repeat
	}
	if s.IterationFrequency == nil {
		if defaults.IterationFrequency == nil {
			return nil, fmt.Errorf("missing iteration-frequency at stage %d", idx)
		}
		s.IterationFrequency = defaults.IterationFrequency
	}
	if *s.IterationFrequency <= 0 {
		return nil, fmt.Errorf("iteration-frequency %s must be positive at stage %d", *s.IterationFrequency, idx)
	}
	if s.Peak == nil {
		if defaults.Peak == nil {
			return nil, fmt.Errorf("missing peak at stage %d", idx)
		}
		s.Peak = defaults.Peak
	}
	if s.Weights == nil {
		if defaults.Weights == nil {
			return nil, fmt.Errorf("missing weights at stage %d", idx)
		}
		s.Weights = defaults.Weights
	}
	if s.StandardDeviation == nil {
		if defaults.StandardDeviation == nil {
			return nil, fmt.Errorf("missing standard-deviation at stage %d", idx)
		}
		s.StandardDeviation = defaults.StandardDeviation
	}
	if s.Distribution == nil {
		if defaults.Distribution == nil {
			return nil, fmt.Errorf("missing distribution at stage %d", idx)
		}
		s.Distribution = defaults.Distribution
	}
	if s.Jitter == nil {
		s.Jitter = defaults.Jitter
	}
	if s.Parameters == nil {
		if defaults.Parameters == nil {
			s.Parameters = &map[string]string{}
		} else {
			s.Parameters = defaults.Parameters
		}
	}

	return s, nil
}

func (s *Stage) validateUsersStage(idx int, defaults Stage) (*Stage, error) {
	if s.Concurrency == nil {
		// validateCommonFields sets defaults.Concurrency from limits.concurrency, which it has
		// already checked, so a bad inherited value can only come from default.concurrency.
		if *defaults.Concurrency < 1 {
			return nil, fmt.Errorf("default.concurrency %d can't be less than 1, inherited by stage %d",
				*defaults.Concurrency, idx)
		}
		s.Concurrency = defaults.Concurrency
	} else if *s.Concurrency < 1 {
		return nil, fmt.Errorf("concurrency %d can't be less than 1 at stage %d", *s.Concurrency, idx)
	}
	if s.Parameters == nil {
		if defaults.Parameters == nil {
			s.Parameters = &map[string]string{}
		} else {
			s.Parameters = defaults.Parameters
		}
	}

	return s, nil
}

// newRateStage builds a stage's rate function twice: with jitter for the run, and without it
// for the stage's schedule, so a preview shows the nominal rate and leaves the run's state alone.
func newRateStage(
	jitter float64,
	calculate func(jitter float64) (*api.Rates, error),
	duration time.Duration,
	params map[string]string,
) (*runnableStage, error) {
	rates, err := calculate(jitter)
	if err != nil {
		return nil, err
	}
	preview, err := calculate(0)
	if err != nil {
		return nil, err
	}

	return &runnableStage{
		StageDuration:     duration,
		IterationDuration: rates.IterationDuration,
		Rate:              rates.Rate,
		PreviewRate:       preview.Rate,
		Jitter:            jitter,
		Params:            params,
	}, nil
}
