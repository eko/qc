package htmlreport

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eko/qc/internal/findings"
	"github.com/eko/qc/ladder"
	"github.com/eko/qc/quality"
)

func laneNames(
	t *timeline,
) []string {
	var out []string
	for _, l := range t.Lanes {
		out = append(out, l.Name)
	}

	return out
}

func TestBucketize(
	t *testing.T,
) {
	nan := math.NaN()

	testCases := []struct {
		name       string
		x, y       []float64
		seconds    float64
		mean, peak []float64
	}{
		{name: "one value per bucket", x: []float64{0, 1}, y: []float64{3, 5}, seconds: 2, mean: []float64{3, 5}, peak: []float64{3, 5}},
		{name: "averages and peaks", x: []float64{0, 0.5, 2, 2.5}, y: []float64{1, 3, 4, 8}, seconds: 8, mean: []float64{2, 6, 6, nan}, peak: []float64{3, 8, 8, nan}},
		{name: "the end of the title belongs to the last bucket", x: []float64{0, 9}, y: []float64{1, 2}, seconds: 2, mean: []float64{1, 2}, peak: []float64{1, 2}},
		{name: "unusable values are left out", x: []float64{-1, 0, 1}, y: []float64{9, nan, math.Inf(1)}, seconds: 3, mean: []float64{nan, nan, nan}, peak: []float64{nan, nan, nan}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			mean, peak := bucketize(testCase.x, testCase.y, testCase.seconds)

			// NaN is not equal to itself: compare what the lane is given.
			assert.Equal(t, laneValues(testCase.mean, 1), laneValues(mean, 1))
			assert.Equal(t, laneValues(testCase.peak, 1), laneValues(peak, 1))
		})
	}
}

func TestTimeline(
	t *testing.T,
) {
	assert.Nil(t, newTimeline(0), "a video of unknown length has no timeline")
	assert.Nil(t, newTimeline(math.NaN()))

	tl := newTimeline(10)
	tl.addCurve(curveSource{Name: "empty"})
	tl.addCells("none", "", nil)
	assert.Empty(t, tl.Lanes, "empty lanes are left out")

	tl.addCells("cells", "2", []laneCell{{span: span{-1, 5}}, {span: span{8, 20}}})
	require.Len(t, tl.Lanes, 1)
	assert.InDelta(t, 0, tl.Lanes[0].Cells[0].Left, 1e-9)
	assert.InDelta(t, 50, tl.Lanes[0].Cells[0].Width, 1e-9)
	assert.InDelta(t, 20, tl.Lanes[0].Cells[1].Width, 1e-9, "cells stay within the title")
}

func TestMonitors(
	t *testing.T,
) {
	m := analysisMonitor(sampleDecodedReport())
	require.NotNil(t, m)
	assert.Equal(t, []string{"Shots", "Events", "Bitrate", "Detail (SI)", "Motion (TI)", "Keyframes"}[:5], laneNames(m.Timeline)[:5])

	m = comparisonMonitor(comparisonWithExtras(quality.ModeSampled, true))
	require.NotNil(t, m)
	assert.Contains(t, laneNames(m.Timeline), "VMAF")
	assert.Contains(t, laneNames(m.Timeline), "Banding")

	html := markup(renderHTML(t, sampleDecodedReport()))
	assert.Equal(t, 1, strings.Count(html, `<figure class="monitor" data-seconds="4.000">`))
	assert.Contains(t, html, `class="cell black" data-t0="0.000" data-t1="0.500"`)
}

func TestBoard(
	t *testing.T,
) {
	assert.Nil(t, newBoard(nil))

	b := newBoard([]ladder.Rung{
		{Width: 1920, Height: 1080, Bitrate: 4e6, CRF: 20, PredictedVMAF: 95, Measured: &ladder.Measurement{Bitrate: 5e6, VMAF: 94.2}},
		{Width: 1280, Height: 720, Bitrate: 2e6, CRF: 22, PredictedVMAF: 89},
		{Width: 1280, Height: 720, Bitrate: 1e6, CRF: 27, PredictedVMAF: 82},
	})
	require.NotNil(t, b)

	require.Len(t, b.Screens, 2, "rungs of one resolution share a screen")
	assert.Equal(t, "1", b.Screens[0].Rungs)
	assert.Equal(t, "2 3", b.Screens[1].Rungs)
	assert.InDelta(t, 2.0/3, b.Screens[1].Width/b.Screens[0].Width, 1e-9, "screens are to scale")
	assert.InDelta(t, b.Screens[0].Y+b.Screens[0].Height, b.Screens[1].Y+b.Screens[1].Height, 1e-9, "on the same floor")

	assert.Equal(t, "94.2", b.Rungs[0].VMAF, "measured values come first")
	assert.True(t, b.Rungs[0].Checked)
	assert.Equal(t, "2.25 GB", b.Rungs[0].PerHour)
	assert.False(t, b.Rungs[1].Checked)
	assert.InDelta(t, 40, b.Rungs[1].Fill, 1e-9)

	html := markup(renderHTML(t, sampleLadder(t, "h264")))
	assert.Equal(t, 2, strings.Count(html, `<li class="rung"`))
	assert.Equal(t, 1, strings.Count(html, "Predicted, not verified"))
}

func TestBundles(
	t *testing.T,
) {
	item := func(code, scope string, level findings.Level) finding {
		f := finding{Level: level, Scope: scope}
		f.Code = findings.Code(code)

		return f
	}
	banding := item("banding", "h264", findings.Warn)

	testCases := []struct {
		name string
		list []finding
		// want is how many findings hide behind each line.
		want []int
	}{
		{name: "none"},
		{name: "two are shown", list: []finding{banding, banding}, want: []int{0, 0}},
		{name: "three are bundled", list: []finding{banding, banding, banding}, want: []int{2}},
		{name: "another ladder starts over", list: []finding{banding, banding, banding, item("banding", "av1", findings.Warn)}, want: []int{2, 0}},
		{name: "another level too", list: []finding{banding, banding, item("banding", "h264", findings.Info)}, want: []int{0, 0, 0}},
		{name: "findings without a code are never alike", list: []finding{{}, {}, {}}, want: []int{0, 0, 0}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var got []int
			for _, b := range bundles(testCase.list) {
				got = append(got, len(b.More))
			}

			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestLaneShapeStaysInItsLane(
	t *testing.T,
) {
	shape := string(laneShape([]float64{0, 5, math.NaN(), 20}, []float64{0, 5, math.NaN(), 20}, 0, 10))

	assert.NotContains(t, shape, "NaN")
	assert.Contains(t, shape, `d="M0,100V100H1V50H2V100ZM3,100V0H4V100Z"`, "a gap stays empty, a value over the range is clamped")
}
