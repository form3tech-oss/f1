package run_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/form3tech-oss/f1/v2/internal/envsettings"
	"github.com/form3tech-oss/f1/v2/internal/run"
	"github.com/form3tech-oss/f1/v2/internal/trigger"
	"github.com/form3tech-oss/f1/v2/internal/ui"
	"github.com/form3tech-oss/f1/v2/pkg/f1/scenarios"
	f1testing "github.com/form3tech-oss/f1/v2/pkg/f1/testing"
)

func executeDryRun(t *testing.T, args ...string) (string, bool, error) {
	t.Helper()

	var scenarioCalled atomic.Bool
	s := scenarios.New().Add(&scenarios.Scenario{
		Name: "test",
		ScenarioFn: func(*f1testing.T) f1testing.RunFn {
			scenarioCalled.Store(true)
			return func(*f1testing.T) {}
		},
	})

	output := ui.NewDiscardOutput()
	cmd := run.Cmd(s, trigger.GetBuilders(output), envsettings.Settings{}, nil, output)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)

	err := cmd.Execute()
	return out.String(), scenarioCalled.Load(), err
}

func TestDryRunPrintsTheRunWithoutRunningIt(t *testing.T) {
	t.Parallel()

	out, scenarioCalled, err := executeDryRun(t,
		"staged", "test", "--stages", "0s:0,10s:10,10s:10", "--max-duration", "1h", "--dry-run")

	require.NoError(t, err)
	assert.False(t, scenarioCalled)
	assert.Contains(t, out, "runs for 20s (trigger ends)")
	assert.Contains(t, out, "starts 145 iterations, peak 10/s at 10s")
}

func TestDryRunAppliesMaxIterations(t *testing.T) {
	t.Parallel()

	out, _, err := executeDryRun(t,
		"constant", "test", "--rate", "10/s", "--max-duration", "1m", "--max-iterations", "25",
		"--dry-run=csv")

	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	assert.Equal(t, "elapsed_seconds,iterations,cumulative", lines[0])
	assert.True(t, strings.HasSuffix(lines[len(lines)-1], ",25"), lines[len(lines)-1])
}

func TestDryRunLeavesOutJitter(t *testing.T) {
	t.Parallel()

	out, _, err := executeDryRun(t,
		"constant", "test", "--rate", "10/s", "--max-duration", "10s", "--jitter", "50", "--dry-run")

	require.NoError(t, err)
	assert.Contains(t, out, "starts 100 iterations, peak 10/s")
	assert.Contains(t, out, "jitter varies each interval by up to 50% at run time: not shown")
}

func TestDryRunReadsLimitsFromAFile(t *testing.T) {
	t.Parallel()

	out, scenarioCalled, err := executeDryRun(t, "file", "../testdata/config-file.yaml", "--dry-run")

	require.NoError(t, err)
	assert.False(t, scenarioCalled)
	assert.Contains(t, out, "starts 85 iterations")
	assert.Contains(t, out, "20 concurrent users from 1.6s to 1.7s")
}

func TestDryRunSkipsFileStagesWithoutDuration(t *testing.T) {
	t.Parallel()

	config := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(config, []byte(`scenario: test
default:
  distribution: none
limits:
  max-duration: 1m
  concurrency: 50
  max-iterations: 0
  ignore-dropped: true
stages:
  - duration: 0s
    mode: constant
    rate: 1/s
  - duration: 2s
    mode: constant
    rate: 5/s
`), 0o600))

	out, _, err := executeDryRun(t, "file", config, "--dry-run")

	require.NoError(t, err)
	assert.Contains(t, out, "starts 10 iterations, peak 5/s")
}

func TestDryRunLeavesOutJitterFromAFile(t *testing.T) {
	t.Parallel()

	config := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(config, []byte(`scenario: test
default:
  jitter: 50
  distribution: none
limits:
  max-duration: 1m
  concurrency: 50
  max-iterations: 0
  ignore-dropped: true
stages:
  - duration: 10s
    mode: constant
    rate: 10/s
`), 0o600))

	out, _, err := executeDryRun(t, "file", config, "--dry-run")

	require.NoError(t, err)
	assert.Contains(t, out, "starts 100 iterations, peak 10/s")
	assert.Contains(t, out, "jitter varies each interval by up to 50% at run time: not shown")
}

func TestDryRunRejectsTooManyIntervals(t *testing.T) {
	t.Parallel()

	_, scenarioCalled, err := executeDryRun(t,
		"constant", "test", "--rate", "1/µs", "--max-duration", "1h", "--dry-run")

	require.ErrorContains(t, err, "--dry-run would step through 3600000001 intervals")
	assert.False(t, scenarioCalled)
}

func TestDryRunRejectsUnknownScenariosAndFormats(t *testing.T) {
	t.Parallel()

	_, _, err := executeDryRun(t, "constant", "missing", "--dry-run")
	require.ErrorContains(t, err, "scenario not defined: missing")

	_, _, err = executeDryRun(t, "constant", "test", "--dry-run=xml")
	require.ErrorContains(t, err, "--dry-run must be table or csv")

	// an empty value must not fall through to a real run.
	_, scenarioCalled, err := executeDryRun(t, "constant", "test", "--dry-run=")
	require.ErrorContains(t, err, `--dry-run must be table or csv, not ""`)
	assert.False(t, scenarioCalled)
}
