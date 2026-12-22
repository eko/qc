package htmlreport

import (
	"cmp"
	"fmt"
	"html/template"
	"math"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/eko/qc/analysis"
	"github.com/eko/qc/internal/htmlreport/svg"
	"github.com/eko/qc/media"
	"github.com/eko/qc/quality"
)

const (
	// maxWorstMoments bounds the moments listed, and worstMomentGap keeps
	// them apart: ten frames of one bad second say one thing.
	maxWorstMoments = 10
	worstMomentGap  = 1.0
	// metricChartHeight is the height of the chart of one metric.
	metricChartHeight = 180
	// scoreClasses is the approximate number of classes of the histogram
	// of scores.
	scoreClasses = 24
)

// scoreLevels are the VMAF the share of the frames is counted under.
var scoreLevels = []float64{95, 90, 80, 70, 60}

// distributionSection shows how the scores spread: what a mean hides.
func distributionSection(
	v *quality.Result,
) (section, bool) {
	if len(v.Frames) < 2 {
		return section{}, false
	}

	scores := make([]float64, len(v.Frames))
	for i, f := range v.Frames {
		scores[i] = f.Score
	}

	stats := []stat{
		{"Median", fmt.Sprintf("%.1f", v.Scored.P50)},
		{"Worst 5% start at", fmt.Sprintf("%.1f", v.Scored.P5)},
		{"Best 5% start at", fmt.Sprintf("%.1f", v.Scored.P95)},
		{"Highest", fmt.Sprintf("%.1f", v.Scored.Max)},
	}

	if v.HarmonicMean > 0 {
		stats = append(stats, stat{"Harmonic mean", fmt.Sprintf("%.2f", v.HarmonicMean)})
	}

	if d := v.Drops; d != nil {
		stats = append(stats, stat{fmt.Sprintf("More than %.0f under the mean", d.Margin), fmt.Sprintf("%.1f%%", d.Share*100)})
	}

	t := &table{Head: []string{"VMAF under", "frames", "share"}}

	for _, level := range scoreLevels {
		n := 0

		for _, s := range scores {
			if s < level {
				n++
			}
		}

		t.Rows = append(t.Rows, []string{fmt.Sprintf("%.0f", level), strconv.Itoa(n), fmt.Sprintf("%.1f%%", float64(n)/float64(len(scores))*100)})
	}

	s := section{
		Title: "Score distribution", Subtitle: "how many frames get each VMAF", Area: areaQuality, Stats: stats, Table: t,
		Charts: []template.HTML{svg.Histogram{
			Title: "Share of the scored frames at each VMAF", Width: chartWidth, Values: scores, Classes: scoreClasses, Color: orange,
			Format: compactNumber, Marks: []svg.Mark{{Value: v.Mean, Label: fmt.Sprintf("mean %.1f", v.Mean)}},
		}.HTML()},
	}

	if v.Mode == quality.ModeSampled && len(v.Frames) < v.FramesTotal {
		s.Notes = []string{"Counted on the sampled frames: a rare bad frame may be missing."}
	}

	return s, true
}

// compactNumber writes a value without trailing zeros.
func compactNumber(
	v float64,
) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

// worstMomentsSection lists the lowest frames, one per moment, with every
// other headline metric there.
func worstMomentsSection(
	v *quality.Result,
) (section, bool) {
	moments := worstMoments(v.Frames, v.Mean)
	if len(moments) < 2 {
		return section{}, false
	}

	var series []string

	t := &table{Head: []string{"time", "frame", "VMAF", "from the mean"}}

	for _, name := range quality.HeadlineSeries() {
		if _, ok := v.Metric(name); ok {
			series = append(series, name)
			t.Head = append(t.Head, quality.DescribeSeries(name).ShortLabel())
		}
	}

	for _, f := range moments {
		row := []string{svg.UnitTime.Format(f.PTS.Seconds()), strconv.Itoa(f.Index), fmt.Sprintf("%.1f", f.Score), fmt.Sprintf("%+.1f", f.Score-v.Mean)}

		for _, name := range series {
			value, ok := f.Metrics[name]
			row = append(row, cellOr(ok, quality.DescribeSeries(name).Format(value)))
		}

		t.Spans = append(t.Spans, span{f.PTS.Seconds(), f.PTS.Seconds()})
		t.Rows = append(t.Rows, row)
	}

	return section{
		Title: "Worst moments", Subtitle: "the lowest scored frames under the mean, at least a second apart", Area: areaQuality, Table: t,
	}, true
}

// worstMoments are the lowest frames under the mean, one per second at
// most.
func worstMoments(
	frames []quality.FrameScore,
	mean float64,
) []quality.FrameScore {
	sorted := slices.Clone(frames)
	slices.SortStableFunc(sorted, func(a, b quality.FrameScore) int { return cmp.Compare(a.Score, b.Score) })

	var out []quality.FrameScore

	for _, f := range sorted {
		if f.Score >= mean {
			break
		}

		near := slices.ContainsFunc(out, func(o quality.FrameScore) bool {
			return math.Abs((o.PTS - f.PTS).Seconds()) < worstMomentGap
		})
		if near {
			continue
		}

		if out = append(out, f); len(out) == maxWorstMoments {
			break
		}
	}

	return out
}

// metricCharts draws every headline metric along the title, but CAMBI,
// which has its own section.
func metricCharts(
	v *quality.Result,
) []template.HTML {
	if len(v.Metrics)*len(v.Frames) > maxTipValues {
		return nil
	}

	var out []template.HTML

	for _, name := range quality.HeadlineSeries() {
		m, ok := v.Metric(name)
		if !ok || name == quality.SeriesCAMBI {
			continue
		}

		x, y, frames := metricColumns(v, name)
		if len(x) < 2 {
			continue
		}

		info := quality.DescribeSeries(name)
		low, high := metricRange(info, m.Scored.Min, m.Scored.Max)
		out = append(out, svg.Chart{
			Title: labelUnit(info) + " per scored frame", Width: chartWidth, Height: metricChartHeight, MaxPoints: maxScorePoints,
			Series: []svg.Series{
				{Name: info.Label, Color: blue, Samples: &svg.Samples{X: x, Y: y, Frames: frames}, Markers: v.Mode == quality.ModeSampled, Digits: info.Decimals},
				{Name: "mean " + info.Format(m.Mean), Color: foreground, Points: referenceLine(x, m.Mean), NoTip: true, Guide: true},
			},
			YMin: math.Floor(low), YMax: math.Ceil(high), X: svg.UnitTime, Y: svg.UnitNumber,
		}.HTML())
	}

	return out
}

// labelUnit names a metric with its unit.
func labelUnit(
	info quality.SeriesInfo,
) string {
	if info.Unit == "" {
		return info.Label
	}

	return info.Label + " (" + info.Unit + ")"
}

// filesSection compares the reference and the encode, property by
// property.
func filesSection(
	c *analysis.Comparison,
) (section, bool) {
	if c.Reference == nil || c.Distorted == nil || c.Reference.Info == nil || c.Distorted.Info == nil {
		return section{}, false
	}

	ref, dist := fileProperties(c.Reference), fileProperties(c.Distorted)
	t := &table{Head: []string{"", "reference", "encode"}}

	for i, p := range ref {
		if p.Value == "" && dist[i].Value == "" {
			continue
		}

		t.Rows = append(t.Rows, []string{p.Label, cmp.Or(p.Value, "–"), cmp.Or(dist[i].Value, "–")})
	}

	s := section{Title: "Reference and encode", Subtitle: "both files side by side", Area: areaFile, Table: t}

	if saved := sizeGap(c); saved != "" {
		s.Stats = []stat{{"Encode against the reference", saved}}
	}

	if chart := bitratesChart(c); chart != "" {
		s.Charts = []template.HTML{chart}
	}

	return s, true
}

// sizeGap words the bitrate of the encode against the reference's.
func sizeGap(
	c *analysis.Comparison,
) string {
	ref, dist := c.Reference.Bitstream, c.Distorted.Bitstream
	if ref == nil || dist == nil || ref.AverageBitrate <= 0 {
		return ""
	}

	return rateShare(float64(dist.AverageBitrate)/float64(ref.AverageBitrate)-1) + " bitrate"
}

// fileProperties are what is compared between two files, always in the
// same order.
func fileProperties(
	r *analysis.Report,
) []stat {
	v, _ := r.Info.PrimaryVideo()
	bitrate, keyframes, largest := "", "", ""

	if bs := r.Bitstream; bs != nil {
		bitrate = bitrateLabel(float64(bs.AverageBitrate))
		keyframes = positive(bs.GOP.MeanInterval.Seconds(), func(s float64) string { return fmt.Sprintf("every %.2fs", s) })
		largest = fmt.Sprintf("%.2f× the average", bs.PeakToAverage)
	}

	return []stat{
		{"File", filepath.Base(r.Info.Path)},
		{"Size", positive(float64(r.Info.Size), sizeLabel)},
		{"Length", clock(r.Info.Duration)},
		{"Codec", codecProfile(v)},
		{"Resolution", fmt.Sprintf("%d×%d", v.Width, v.Height)},
		{"Frame rate", fmt.Sprintf("%.3f fps", v.AvgFrameRate.Float())},
		{"Pixel format", v.PixelFormat},
		{"Dynamic range", string(v.HDR.DynamicRange)},
		{"Average bitrate", bitrate},
		{"Bits per pixel", bitsPerPixel(averageBitrate(r), v.Width, v.Height, v.AvgFrameRate.Float())},
		{"Peak bitrate", largest},
		{"Keyframes", keyframes},
	}
}

func codecProfile(
	v media.VideoStream,
) string {
	if v.Profile == "" {
		return v.Codec
	}

	return v.Codec + " " + v.Profile
}

func averageBitrate(
	r *analysis.Report,
) float64 {
	if r.Bitstream == nil {
		return 0
	}

	return float64(r.Bitstream.AverageBitrate)
}

// bitratesChart draws the bitrates of both files, on a log scale: a
// mezzanine is often ten times its encode.
func bitratesChart(
	c *analysis.Comparison,
) template.HTML {
	var series []svg.Series

	for _, f := range []struct {
		name, color string
		report      *analysis.Report
	}{{"reference", blue, c.Reference}, {"encode", orange, c.Distorted}} {
		if f.report.Bitstream == nil || len(f.report.Bitstream.Bitrate) < 2 {
			return ""
		}

		samples := &svg.Samples{}

		for _, b := range f.report.Bitstream.Bitrate {
			if b.Bitrate > 0 {
				samples.X, samples.Y = append(samples.X, b.Start.Seconds()), append(samples.Y, float64(b.Bitrate))
			}
		}

		series = append(series, svg.Series{Name: f.name, Color: f.color, Samples: samples})
	}

	return svg.Chart{
		Title: "Bitrate of both files, log scale", Width: chartWidth, Height: timeChartHeight, Series: series, X: svg.UnitTime, Y: svg.UnitBitrate, LogY: true,
	}.HTML()
}
