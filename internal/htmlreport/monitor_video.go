package htmlreport

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/eko/qc/analysis"
	"github.com/eko/qc/audio/loudness"
	"github.com/eko/qc/bitstream"
	"github.com/eko/qc/internal/htmlreport/svg"
	"github.com/eko/qc/media"
	"github.com/eko/qc/quality"
)

// maxKeyframeCells bounds the keyframes drawn on the timeline: more would
// touch each other.
const maxKeyframeCells = 240

// analysisMonitor is the timeline of an analysed video, nil when there is
// nothing to draw.
func analysisMonitor(
	r *analysis.Report,
) *monitor {
	if r == nil || r.Info == nil {
		return nil
	}

	t := newTimeline(r.Info.Duration.Seconds())
	if t == nil {
		return nil
	}

	if r.Video != nil {
		t.addCells("Shots", plural(len(r.Video.Shots), "shot"), shotCells(r))
	}

	if events := eventCells(r); len(events) > 0 {
		t.addCells("Events", plural(len(events), "event"), events)
	}

	t.addBitrate(r.Bitstream, toneSignal)
	t.addComplexity(r)
	t.addLoudness(r)
	t.addKeyframes(r.Bitstream)

	return t.monitor("Timeline of the video")
}

// monitor frames the timeline, nil when no lane was drawn.
func (t *timeline) monitor(
	title string,
) *monitor {
	if len(t.Lanes) == 0 {
		return nil
	}

	return &monitor{Title: title, Timeline: t}
}

// shotCells are the shots, each as bright as its picture: the strip of
// the title.
func shotCells(
	r *analysis.Report,
) []laneCell {
	cells := make([]laneCell, 0, len(r.Video.Shots))

	for i, s := range r.Video.Shots {
		light := 45.0
		if mean, ok := meanLuma(r.Frames, s.Interval); ok {
			light = darkestShot + (100-darkestShot)*mean/maxLuma
		}

		cells = append(cells, laneCell{
			span: spanOf(s.Interval), Kind: "shot", Light: light,
			Title: fmt.Sprintf("Shot %d, %s to %s: SI %.0f, TI %.0f, %s", i+1, clock(s.Start), clock(s.End), s.SIMean, s.TIMean, bitrateLabel(float64(s.Bitrate))),
		})
	}

	return cells
}

// meanLuma is the mean luma of the frames of an interval.
func meanLuma(
	f *analysis.FrameSeries,
	iv media.Interval,
) (float64, bool) {
	if f == nil {
		return 0, false
	}

	sum, n := 0.0, 0

	from, _ := slices.BinarySearch(f.PTS, iv.Start)
	for i := from; i < min(len(f.PTS), len(f.LumaMean)) && f.PTS[i] < iv.End; i++ {
		sum += f.LumaMean[i]
		n++
	}

	if n == 0 {
		return 0, false
	}

	return sum / float64(n), true
}

// eventCells are the black, frozen, shaky and silent parts of a video.
func eventCells(
	r *analysis.Report,
) []laneCell {
	var cells []laneCell

	add := func(kind, what string, iv media.Interval) {
		cells = append(cells, laneCell{span: spanOf(iv), Kind: kind, Title: fmt.Sprintf("%s, %s to %s", what, clock(iv.Start), clock(iv.End))})
	}

	if v := r.Video; v != nil {
		for _, s := range v.Shots {
			if s.Camera != nil && s.Camera.Shaky {
				add("shaky", "Shaky shot", s.Interval)
			}
		}

		for _, iv := range v.Black.Segments {
			add("black", "Black picture", iv)
		}

		for _, iv := range v.Freeze.Segments {
			add("frozen", "Frozen picture", iv)
		}
	}

	if r.Audio != nil {
		for i := range r.Audio.Tracks {
			t := &r.Audio.Tracks[i]
			for _, iv := range t.Defects.Silence {
				add("silence", fmt.Sprintf("Silence on audio #%d", t.Stream), media.Interval{Start: t.Start + iv.Start, End: t.Start + iv.End})
			}
		}
	}

	return cells
}

// addBitrate draws the bitrate of a stream.
func (t *timeline) addBitrate(
	bs *bitstream.Report,
	tone string,
) {
	if bs == nil {
		return
	}

	windows := fullWindows(bs)
	x, y := make([]float64, len(windows)), make([]float64, len(windows))

	for i, b := range windows {
		x[i], y[i] = b.Start.Seconds(), float64(b.Bitrate)
	}

	x, y = hold(x, y, t.Seconds)
	t.addCurve(curveSource{Name: "Bitrate", X: x, Y: y, Unit: svg.UnitBitrate, Tone: tone, Value: bitrateLabel(float64(bs.AverageBitrate))})
}

// fullWindows are the bitrates of the title but the last one when it covers
// less than half a window: the bitrate of three frames says nothing.
func fullWindows(
	bs *bitstream.Report,
) []bitstream.BitratePoint {
	n := len(bs.Bitrate)
	if n > 1 && bs.Duration > 0 && bs.Duration-bs.Bitrate[n-1].Start < bs.Interval/2 {
		n--
	}

	return bs.Bitrate[:n]
}

// addComplexity draws the detail and the motion of the picture, and the
// light of an HDR one.
func (t *timeline) addComplexity(
	r *analysis.Report,
) {
	f := r.Frames
	if f == nil || r.Video == nil {
		return
	}

	x := durations(f.PTS)
	t.addCurve(curveSource{Name: "Detail (SI)", X: x, Y: f.SI, Unit: svg.UnitNumber, Digits: 1, Tone: toneSecond, Value: fmt.Sprintf("%.1f", r.Video.SITI.SISummary.Mean)})
	t.addCurve(curveSource{Name: "Motion (TI)", X: x, Y: f.TI, Unit: svg.UnitNumber, Digits: 1, Tone: toneSecond, Value: fmt.Sprintf("%.1f", r.Video.SITI.TISummary.Mean)})

	if l := r.Video.Light; l != nil && len(f.RobustPeakNits) > 0 {
		t.addCurve(curveSource{Name: "Light (cd/m²)", X: x, Y: f.RobustPeakNits, Unit: svg.UnitNumber, Tone: toneSecond, Value: fmt.Sprintf("%.0f", l.MaxCLLRobust)})
	}
}

// addLoudness draws the short-term loudness of the default track.
func (t *timeline) addLoudness(
	r *analysis.Report,
) {
	track, ok := defaultTrack(r)
	if !ok || track.Loudness.Integrated <= loudness.Floor {
		return
	}

	y := track.Loudness.Series.ShortTerm
	t.addCurve(curveSource{
		Name: "Loudness (LUFS)", X: stepTimes(track, len(y)), Y: y, Unit: svg.UnitNumber, Digits: 1, Tone: toneSecond,
		Low: loudnessFloor, High: -5, Value: fmt.Sprintf("%.1f", track.Loudness.Integrated),
	})
}

// addKeyframes marks the keyframes: where a player can start or switch.
func (t *timeline) addKeyframes(
	bs *bitstream.Report,
) {
	if bs == nil || len(bs.Keyframes) > maxKeyframeCells {
		return
	}

	cells := make([]laneCell, 0, len(bs.Keyframes))
	for _, k := range bs.Keyframes {
		cells = append(cells, laneCell{span: span{k.Seconds(), k.Seconds()}, Kind: "keyframe", Title: "Keyframe at " + clock(k)})
	}

	t.addCells("Keyframes", strconv.Itoa(len(cells)), cells)
}

// comparisonMonitor is the timeline of a measured encode: its quality,
// the other headline metrics, its bitrate and what is wrong where.
func comparisonMonitor(
	c *analysis.Comparison,
) *monitor {
	v := c.VMAF

	seconds := 0.0
	if c.Distorted != nil && c.Distorted.Info != nil {
		seconds = c.Distorted.Info.Duration.Seconds()
	}

	if n := len(v.Frames); n > 0 {
		seconds = max(seconds, v.Frames[n-1].PTS.Seconds())
	}

	t := newTimeline(seconds)
	if t == nil {
		return nil
	}

	x, y := make([]float64, len(v.Frames)), make([]float64, len(v.Frames))
	for i, f := range v.Frames {
		x[i], y[i] = f.PTS.Seconds(), f.Score
	}

	t.addCurve(curveSource{Name: "VMAF", X: x, Y: y, Unit: svg.UnitNumber, Digits: 1, Tone: toneSignal, Low: floor10(v.Scored.Min), High: maxVMAF, Value: fmt.Sprintf("%.1f", v.Mean)})

	for _, name := range quality.HeadlineSeries() {
		m, ok := v.Metric(name)
		if !ok {
			continue
		}

		info := quality.DescribeSeries(name)
		mx, my, _ := metricColumns(v, name)
		low, high := metricRange(info, m.Scored.Min, m.Scored.Max)
		t.addCurve(curveSource{Name: info.ShortLabel(), X: mx, Y: my, Unit: svg.UnitNumber, Digits: info.Decimals, Tone: toneSecond, Low: low, High: high, Value: info.Format(m.Mean)})
	}

	if b := v.Banding; b != nil {
		cells := make([]laneCell, 0, len(b.Segments))
		for _, s := range b.Segments {
			cells = append(cells, laneCell{span: spanOf(s.Interval), Kind: "shaky", Title: fmt.Sprintf("Visible banding, %s to %s: CAMBI up to %.1f", clock(s.Start), clock(s.End), s.Peak)})
		}

		t.addCells("Banding", plural(len(cells), "segment"), cells)
	}

	if c.Distorted != nil {
		t.addBitrate(c.Distorted.Bitstream, toneSecond)
	}

	return t.monitor("Timeline of the encode")
}

// metricColumns are the times, values and frame numbers of a series of
// the scored frames.
func metricColumns(
	v *quality.Result,
	name string,
) (x, y []float64, frames []int) {
	for _, f := range v.Frames {
		if value, ok := f.Metrics[name]; ok {
			x, y, frames = append(x, f.PTS.Seconds()), append(y, value), append(frames, f.Index)
		}
	}

	return x, y, frames
}

// metricRange bounds the drawing of a metric: from zero when lower is
// better, else around what was measured, with room below.
func metricRange(
	info quality.SeriesInfo,
	lowest, highest float64,
) (low, high float64) {
	if info.LowerIsBetter {
		return 0, max(highest, 1)
	}

	room := max((highest-lowest)/2, 1)

	return lowest - room, highest + room/2
}
