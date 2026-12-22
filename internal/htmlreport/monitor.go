package htmlreport

import (
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"

	"github.com/eko/qc/internal/htmlreport/svg"
)

// monitor is the picture that opens a report: the timeline of a video, or
// the screens of a ladder.
type monitor struct {
	Title string
	// Timeline is set for a video, Board for a ladder.
	Timeline *timeline
	Board    *board
}

// timeline shows a video as an editing bench does: one lane per measure,
// all on the same time axis. The page script adds a playhead reading every
// lane, and zooms the charts of the page on what is selected.
type timeline struct {
	Seconds float64
	Ruler   []rulerTick
	Lanes   []lane
}

// rulerTick is a labelled time of the ruler, At percent of the axis.
type rulerTick struct {
	At    float64
	Label string
}

// lane is a line of the timeline: a curve, or cells.
type lane struct {
	Name string
	// Value sums the lane up on its right; the script replaces it with the
	// value under the playhead.
	Value string
	// Tone colours the curve: signal for the measure the report is about.
	Tone  string
	Shape template.HTML
	// Values are the bucket averages the playhead reads, comma-separated
	// ("" where nothing was measured), in Unit with Digits decimals.
	Values string
	Unit   svg.Unit
	Digits int
	Cells  []laneCell
}

// laneCell is a time range of a lane, linking the charts to it.
type laneCell struct {
	span

	Left, Width float64
	Title       string
	// Kind styles an event; Light is the brightness of a shot, in percent.
	Kind  string
	Light float64
}

const (
	// laneBuckets is the resolution of a lane: about one bucket per two
	// pixels of a wide page.
	laneBuckets = 480
	// laneUnits is the height of the drawing of a lane, stretched to its
	// box.
	laneUnits = 100
	// maxLaneCells bounds the cells of a lane: under a pixel wide, a cell
	// is only weight.
	maxLaneCells = 600
	// rulerTicks is the approximate number of labelled times.
	rulerTicks = 8
	// darkestShot keeps black shots apart from the screen behind them.
	darkestShot = 14
)

// Tones of the lanes.
const (
	toneSignal = "signal"
	toneSecond = "second"
)

// curveSource is what a lane draws: values at times, in seconds.
type curveSource struct {
	Name   string
	X, Y   []float64
	Unit   svg.Unit
	Digits int
	Tone   string
	// Low and High bound the drawing; both zero fit it to the values.
	Low, High float64
	// Value sums the lane up.
	Value string
}

// lastTick is the position from which a label would leave the ruler.
const lastTick = 94

// newTimeline is an empty timeline of a video, nil when its length is
// unknown.
func newTimeline(
	seconds float64,
) *timeline {
	if seconds <= 0 || math.IsInf(seconds, 0) || math.IsNaN(seconds) {
		return nil
	}

	t := &timeline{Seconds: seconds}
	for _, tick := range svg.TimeTicks(seconds, rulerTicks) {
		if at := tick.At / seconds * 100; at <= lastTick {
			t.Ruler = append(t.Ruler, rulerTick{At: at, Label: tick.Label})
		}
	}

	return t
}

// addCurve adds a lane drawing a curve; a curve without a value in the
// title is left out.
func (t *timeline) addCurve(
	c curveSource,
) {
	mean, peak := bucketize(c.X, c.Y, t.Seconds)

	low, high := c.Low, c.High
	if low == 0 && high == 0 {
		low, high = math.Inf(1), math.Inf(-1)

		for i := range mean {
			if !math.IsNaN(mean[i]) {
				low, high = min(low, mean[i], 0), max(high, peak[i])
			}
		}
	}

	if math.IsInf(low, 0) || high <= low {
		return
	}

	t.Lanes = append(t.Lanes, lane{
		Name: c.Name, Value: c.Value, Tone: c.Tone, Unit: c.Unit, Digits: c.Digits,
		Shape: laneShape(mean, peak, low, high), Values: laneValues(mean, c.Digits),
	})
}

// addCells adds a lane of time ranges.
func (t *timeline) addCells(
	name, value string,
	cells []laneCell,
) {
	if len(cells) == 0 || len(cells) > maxLaneCells {
		return
	}

	for i := range cells {
		c := &cells[i]
		from, to := max(c.From, 0), min(max(c.To, c.From), t.Seconds)
		c.Left = min(from/t.Seconds*100, 100)
		c.Width = max(to-from, 0) / t.Seconds * 100
	}

	t.Lanes = append(t.Lanes, lane{Name: name, Value: value, Cells: cells})
}

// bucketize averages values over the buckets of a lane, and keeps their
// peaks; a bucket nothing was measured in is NaN.
func bucketize(
	x, y []float64,
	seconds float64,
) (mean, peak []float64) {
	// Fewer values than buckets would leave a comb of empty ones.
	n := max(min(len(x), laneBuckets), 1)
	mean, peak = make([]float64, n), make([]float64, n)
	counts := make([]int, n)

	for i := range min(len(x), len(y)) {
		if math.IsNaN(y[i]) || math.IsInf(y[i], 0) || x[i] < 0 {
			continue
		}

		b := min(int(x[i]/seconds*float64(n)), n-1)
		if counts[b] == 0 {
			peak[b] = y[i]
		}

		mean[b] += y[i]
		peak[b] = max(peak[b], y[i])
		counts[b]++
	}

	for b, count := range counts {
		if count == 0 {
			mean[b], peak[b] = math.NaN(), math.NaN()

			// The rounding of a timestamp leaves one bucket empty next to a
			// full one: that is no gap in the measures.
			if b > 0 && counts[b-1] > 0 {
				mean[b], peak[b] = mean[b-1], peak[b-1]
			}

			continue
		}

		mean[b] /= float64(count)
	}

	return mean, peak
}

// hold fills the empty buckets of a coarse series with the value before
// them: a bitrate per second holds for the second.
func hold(
	x, y []float64,
	seconds float64,
) ([]float64, []float64) {
	var hx, hy []float64

	at := 0

	for b := range laneBuckets {
		t := (float64(b) + 0.5) * seconds / laneBuckets
		for at+1 < min(len(x), len(y)) && x[at+1] <= t {
			at++
		}

		if at < min(len(x), len(y)) && x[at] <= t {
			hx, hy = append(hx, t), append(hy, y[at])
		}
	}

	return hx, hy
}

// laneShape draws the averages as columns touching each other, their peaks
// fainter behind.
func laneShape(
	mean, peak []float64,
	low, high float64,
) template.HTML {
	columns := func(values []float64) string {
		var b strings.Builder

		for i := 0; i < len(values); i++ {
			if math.IsNaN(values[i]) {
				continue
			}

			fmt.Fprintf(&b, "M%d,%d", i, laneUnits)

			for ; i < len(values) && !math.IsNaN(values[i]); i++ {
				share := max(0, min(1, (values[i]-low)/(high-low)))
				fmt.Fprintf(&b, "V%.0fH%d", (1-share)*laneUnits, i+1)
			}

			fmt.Fprintf(&b, "V%dZ", laneUnits)
		}

		return b.String()
	}

	return template.HTML(fmt.Sprintf( //nolint:gosec // numbers only
		`<svg class="lane-shape" viewBox="0 0 %d %d" preserveAspectRatio="none" aria-hidden="true"><path class="lane-peak" d="%s"/><path class="lane-mean" d="%s"/></svg>`,
		len(mean), laneUnits, columns(peak), columns(mean)))
}

// laneValues writes the averages for the playhead.
func laneValues(
	mean []float64,
	digits int,
) string {
	parts := make([]string, len(mean))

	for i, v := range mean {
		if !math.IsNaN(v) {
			parts[i] = strconv.FormatFloat(v, 'f', digits, 64)
		}
	}

	return strings.Join(parts, ",")
}
