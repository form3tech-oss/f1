package dryrun

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

const targetRows = 20

const bars = "▁▂▃▄▅▆▇█"

// maxBuckets caps the fine-grained buckets a Table keeps while ticks arrive.
const maxBuckets = 100_000

// rowWidths returns the widths a row can have, narrowest first.
func rowWidths() []time.Duration {
	return []time.Duration{
		time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
		time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
		time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
	}
}

// Table groups ticks into about 20 rows of equal width. It counts ticks in fine buckets and
// picks the row width when it writes, so a run that stops early, at --max-iterations, still
// gets about 20 rows.
type Table struct {
	base    time.Duration
	buckets []uint64
	ticks   bool
	// end is when the interval of the latest tick ends.
	end time.Duration
}

// NewTable sizes the buckets for a run that lasts up to duration.
func NewTable(duration time.Duration) *Table {
	widths := rowWidths()
	base := widths[len(widths)-1]
	for _, w := range widths {
		if duration <= w*maxBuckets {
			base = w
			break
		}
	}
	return &Table{base: base}
}

// Visit adds a tick to its bucket.
func (t *Table) Visit(tick Tick) {
	t.ticks = true
	t.end = max(t.end, tick.Elapsed+tick.Interval)
	i := int(tick.Elapsed / t.base)
	for len(t.buckets) <= i {
		t.buckets = append(t.buckets, 0)
	}
	t.buckets[i] += tick.Iterations
}

// Write prints the summary and the rows.
func (t *Table) Write(w io.Writer, plan Plan, description string, notes []string) error {
	p := &printer{w: w}
	p.printf("dry run: %s\n", description)
	p.printf("runs for %s (%s) from %s\n", formatElapsed(plan.Duration), stopDescription(plan.StopReason),
		plan.Start.UTC().Format("2006-01-02 15:04:05 MST"))
	if t.ticks {
		p.printf("starts %s iterations, peak %s/s at %s\n",
			formatCount(plan.Total), formatRate(plan.PeakPerSecond), formatElapsed(plan.PeakAt))
	}
	for _, u := range plan.Users {
		p.printf("%d concurrent users from %s to %s start iterations as fast as they finish: not counted\n",
			u.Users, formatElapsed(u.Start), formatElapsed(u.End))
	}
	for _, note := range notes {
		p.printf("%s\n", note)
	}

	if !t.ticks {
		return p.err
	}

	width := t.rowWidth(plan.Duration)
	perRow := int(width / t.base)
	// rates cover the intervals of the ticks, which can end after the run stops starting them.
	end := max(plan.Duration, t.end)

	rows := int(math.Ceil(float64(plan.Duration) / float64(width)))
	rows = max(rows, (len(t.buckets)+perRow-1)/perRow, 1)

	peakRate := 0.0
	for i := range rows {
		peakRate = max(peakRate, t.rowRate(i, width, end))
	}

	p.printf("\n%10s  %10s  %12s\n", "elapsed", "rate/s", "total")
	cumulative := uint64(0)
	for i := range rows {
		start := time.Duration(i) * width
		cumulative += t.rowSum(i, width)
		rate := t.rowRate(i, width, end)

		rateText := formatRate(rate)
		if users := usersAt(plan.Users, start, start+width); users > 0 {
			rateText = fmt.Sprintf("%d users", users)
		}
		row := fmt.Sprintf("%10s  %10s  %12s  %s",
			formatElapsed(start), rateText, formatCount(cumulative), bar(rate, peakRate))
		p.printf("%s\n", strings.TrimRight(row, " "))
	}
	return p.err
}

// rowWidth picks the narrowest width, a whole number of buckets, that fits duration in about
// 20 rows.
func (t *Table) rowWidth(duration time.Duration) time.Duration {
	width := t.base
	for _, w := range rowWidths() {
		if w < t.base || w%t.base != 0 {
			continue
		}
		width = w
		if duration <= w*targetRows {
			break
		}
	}
	return width
}

func (t *Table) rowSum(i int, width time.Duration) uint64 {
	perRow := int(width / t.base)
	sum := uint64(0)
	for j := i * perRow; j < min((i+1)*perRow, len(t.buckets)); j++ {
		sum += t.buckets[j]
	}
	return sum
}

func (t *Table) rowRate(i int, width, end time.Duration) float64 {
	start := time.Duration(i) * width
	covered := min(width, end-start)
	if covered <= 0 {
		covered = width
	}
	return float64(t.rowSum(i, width)) / covered.Seconds()
}

// CSV writes one row per tick.
type CSV struct {
	p *printer
}

// NewCSV writes the header row.
func NewCSV(w io.Writer) *CSV {
	c := &CSV{p: &printer{w: w}}
	c.p.printf("elapsed_seconds,iterations,cumulative\n")
	return c
}

// Visit writes a tick's row.
func (c *CSV) Visit(tick Tick) {
	c.p.printf("%s,%d,%d\n", strconv.FormatFloat(tick.Elapsed.Seconds(), 'f', -1, 64), tick.Iterations, tick.Cumulative)
}

// Err returns the first write error.
func (c *CSV) Err() error {
	return c.p.err
}

type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err != nil {
		return
	}
	_, p.err = fmt.Fprintf(p.w, format, args...)
}

func usersAt(stages []UsersStage, start, end time.Duration) int {
	for _, u := range stages {
		if u.Start < end && start < u.End {
			return u.Users
		}
	}
	return 0
}

func stopDescription(reason StopReason) string {
	switch reason {
	case StopMaxIterations:
		return "--max-iterations reached"
	case StopTrigger:
		return "trigger ends"
	case StopMaxDuration:
		return "--max-duration"
	default:
		return string(reason)
	}
}

func bar(rate, peak float64) string {
	if rate <= 0 || peak <= 0 {
		return ""
	}
	levels := []rune(bars)
	level := int(math.Ceil(rate/peak*float64(len(levels)))) - 1
	return string(levels[min(max(level, 0), len(levels)-1)])
}

func formatRate(rate float64) string {
	if rate >= 100 || rate == math.Trunc(rate) {
		return formatCount(uint64(math.Round(rate)))
	}
	return strconv.FormatFloat(rate, 'f', 1, 64)
}

func formatCount(n uint64) string {
	s := strconv.FormatUint(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// formatElapsed prints d as 1h05m, 4m30s, 15s or 1.7s.
func formatElapsed(d time.Duration) string {
	if d < time.Minute && d%time.Second != 0 {
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	}
	d = d.Round(time.Second)
	h := d / time.Hour
	m := (d % time.Hour) / time.Minute
	s := (d % time.Minute) / time.Second
	switch {
	case h > 0 && s == 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh%02dm%02ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}
