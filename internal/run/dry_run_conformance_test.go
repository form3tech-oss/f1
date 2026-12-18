package run_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/form3tech-oss/f1/v2/internal/envsettings"
	"github.com/form3tech-oss/f1/v2/internal/metrics"
	"github.com/form3tech-oss/f1/v2/internal/run"
	"github.com/form3tech-oss/f1/v2/internal/trigger"
	"github.com/form3tech-oss/f1/v2/internal/ui"
	"github.com/form3tech-oss/f1/v2/pkg/f1/scenarios"
	f1testing "github.com/form3tech-oss/f1/v2/pkg/f1/testing"
)

// The dry run reimplements how a run steps through a trigger's schedule. These tests run each
// trigger for real and check that the preview predicts exactly the iterations it starts, so a
// change to the run's timing that the preview doesn't follow fails here.

const conformanceFile = `scenario: test
default:
  distribution: regular
limits:
  max-duration: 10s
  concurrency: 100
  max-iterations: 0
  ignore-dropped: true
stages:
  # a stage stops starting iterations 20ms before it ends: the tick at 1000ms is
  # inside that margin, so neither the run nor the preview starts it
  - duration: 1001ms
    mode: constant
    rate: 5/100ms
  - duration: 500ms
    mode: constant
    rate: 10/100ms
  - duration: 1s
    mode: ramp
    start-rate: 1/100ms
    end-rate: 6/100ms
  - duration: 5ms
    mode: constant
    rate: 50/100ms
  - duration: 800ms
    mode: staged
    stages: "0s:0,400ms:30,400ms:30"
    iteration-frequency: 200ms
`

func TestDryRunPredictsTheRealRun(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		args []string
	}{
		{
			name: "constant",
			args: []string{"constant", "test", "--rate", "10/100ms", "--max-duration", "1s"},
		},
		{
			name: "constant spread over 100ms steps",
			args: []string{"constant", "test", "--rate", "7/s", "--max-duration", "2s"},
		},
		{
			name: "constant with random distribution",
			args: []string{"constant", "test", "--rate", "20/s", "--distribution", "random", "--max-duration", "1s"},
		},
		{
			// the run stops starting iterations 10ms before --max-duration: the tick at
			// 1000ms is inside that window, so neither the run nor the preview starts it
			name: "constant with a tick in the run's last 10ms",
			args: []string{"constant", "test", "--rate", "5/100ms", "--max-duration", "1001ms"},
		},
		{
			name: "constant stopped by max-iterations",
			args: []string{"constant", "test", "--rate", "10/100ms", "--max-duration", "2s", "--max-iterations", "35"},
		},
		{
			name: "staged, ended by its stages",
			args: []string{
				"staged", "test", "--stages", "0s:0,1s:20,500ms:20", "--iterationFrequency", "100ms",
				"--max-duration", "5s",
			},
		},
		{
			name: "ramp",
			args: []string{
				"ramp", "test", "--start-rate", "1/100ms", "--end-rate", "10/100ms", "--ramp-duration", "1s",
				"--max-duration", "1s",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assertDryRunPredicts(t, test.args)
		})
	}

	t.Run("file", func(t *testing.T) {
		t.Parallel()

		config := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(config, []byte(conformanceFile), 0o600))

		assertDryRunPredicts(t, []string{"file", config})
	})
}

func assertDryRunPredicts(t *testing.T, args []string) {
	t.Helper()

	preview, _, err := executeDryRun(t, append(args, "--dry-run=csv")...)
	require.NoError(t, err)
	predicted := lastCumulative(t, preview)

	started := executeRealRun(t, args)

	assert.Equal(t, predicted, started, "the dry run predicted %d iterations, the run started %d",
		predicted, started)
}

func executeRealRun(t *testing.T, args []string) uint64 {
	t.Helper()

	var started atomic.Uint64
	s := scenarios.New().Add(&scenarios.Scenario{
		Name: "test",
		ScenarioFn: func(*f1testing.T) f1testing.RunFn {
			return func(*f1testing.T) { started.Add(1) }
		},
	})

	output := ui.NewDiscardOutput()
	cmd := run.Cmd(s, trigger.GetBuilders(output), envsettings.Settings{},
		metrics.NewInstance(prometheus.NewRegistry(), true, nil), output)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)

	require.NoError(t, cmd.Execute(), out.String())
	return started.Load()
}

func lastCumulative(t *testing.T, csv string) uint64 {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(csv), "\n")
	require.NotEmpty(t, lines)
	if len(lines) == 1 {
		return 0
	}
	fields := strings.Split(lines[len(lines)-1], ",")
	require.Len(t, fields, 3, lines[len(lines)-1])
	cumulative, err := strconv.ParseUint(fields[2], 10, 64)
	require.NoError(t, err)
	return cumulative
}
