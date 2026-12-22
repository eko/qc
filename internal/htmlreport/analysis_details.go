package htmlreport

import (
	"cmp"
	"fmt"
	"html/template"
	"slices"
	"strconv"

	"github.com/eko/qc/analysis"
	"github.com/eko/qc/bitstream"
	"github.com/eko/qc/internal/htmlreport/svg"
	"github.com/eko/qc/media"
)

const (
	// halfHeight is the height of the charts drawn two in a row.
	halfHeight = 300
	// maxSegmentRows bounds the black and frozen segments listed.
	maxSegmentRows = 60
	// bitrateClasses is the approximate number of classes of the histogram
	// of bitrates.
	bitrateClasses = 16
	// minWindows is the least number of bitrate windows worth a histogram.
	minWindows = 8
)

// bitrateDetails are the stats of the packets a player or a packager
// looks at.
func bitrateDetails(
	bs *bitstream.Report,
	v media.VideoStream,
) []stat {
	var out []stat

	add := func(label, value string) {
		if value != "" {
			out = append(out, stat{label, value})
		}
	}

	add("Peak at", positive(bs.PeakAt.Seconds(), func(float64) string { return clock(bs.PeakAt) }))
	add("Bits per pixel", bitsPerPixel(float64(bs.AverageBitrate), v.Width, v.Height, v.AvgFrameRate.Float()))

	if g := bs.GOP; g.MaxInterval > 0 {
		spacing := fmt.Sprintf("%.2f to %.2fs", g.MinInterval.Seconds(), g.MaxInterval.Seconds())
		if g.MinInterval == g.MaxInterval {
			spacing = fmt.Sprintf("%.2fs", g.MaxInterval.Seconds())
		}

		if g.Fixed && g.KeyframeCount > 2 {
			spacing = fmt.Sprintf("fixed, %.2fs", g.MaxInterval.Seconds())
		}

		add("Keyframe spacing", spacing)
	}

	add("Median frame", positive(float64(bs.FrameSize.P50), bytesLabel))
	add("Largest frame", positive(float64(bs.FrameSize.Max), bytesLabel))
	add("Video data", positive(float64(bs.TotalBytes), sizeLabel))

	return out
}

// bitrateHistogram shows how long the video spends at each bitrate.
func bitrateHistogram(
	bs *bitstream.Report,
) template.HTML {
	windows := fullWindows(bs)
	if len(windows) < minWindows {
		return ""
	}

	rates := make([]float64, len(windows))
	for i, b := range windows {
		rates[i] = float64(b.Bitrate)
	}

	return svg.Histogram{
		Title: "Share of the time at each bitrate", Width: chartWidth, Values: rates, Classes: bitrateClasses, Color: orange,
		Format: svg.UnitBitrate.Compact, Marks: []svg.Mark{{Value: float64(bs.AverageBitrate), Label: "average"}},
	}.HTML()
}

// shotMap places every shot by its detail and its motion: what is hard to
// encode is up and to the right.
func shotMap(
	shots []analysis.ShotReport,
) template.HTML {
	if len(shots) < 2 {
		return ""
	}

	samples := &svg.Samples{}

	order := make([]int, len(shots))
	for i := range order {
		order[i] = i
	}

	// Charts look their samples up by x.
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(shots[a].SIMean, shots[b].SIMean) })

	for _, i := range order {
		s := shots[i]
		samples.X, samples.Y = append(samples.X, s.SIMean), append(samples.Y, s.TIMean)
		samples.Details = append(samples.Details, svg.Detail{
			Title: fmt.Sprintf("Shot %d", i+1),
			Fields: []svg.Field{
				{Label: "from", Value: clock(s.Start)}, {Label: "to", Value: clock(s.End)},
				{Label: "detail (SI)", Value: fmt.Sprintf("%.1f", s.SIMean)}, {Label: "motion (TI)", Value: fmt.Sprintf("%.1f", s.TIMean)},
				{Label: "bitrate", Value: bitrateLabel(float64(s.Bitrate))}, {Label: "camera", Value: cameraCell(s.Camera)},
			},
		})
	}

	return svg.Chart{
		Title: "Shots by detail (SI, across) and motion (TI, up)", Width: chartWidth, Height: halfHeight,
		Series: []svg.Series{{Name: "shot", Color: orange, Samples: samples, Markers: true, Digits: 1}},
		X:      svg.UnitNumber, Y: svg.UnitNumber, Nearest: true,
	}.HTML()
}

// lumaStats sum the levels of the luma up.
func lumaStats(
	v *analysis.VideoReport,
) []stat {
	l := v.Levels
	if l.GlobalMax <= l.GlobalMin {
		return nil
	}

	return []stat{
		{"Darkest / brightest luma", fmt.Sprintf("%.0f / %.0f", l.GlobalMin, l.GlobalMax)},
		{"Mean luma", fmt.Sprintf("%.0f", l.MeanSummary.Mean)},
		{"Luma out of range", fmt.Sprintf("%.2f%% of the samples", l.OutOfRangeSummary.Mean*100)},
	}
}

// gapSection lists the black and the frozen segments.
func gapSection(
	v *analysis.VideoReport,
) (section, bool) {
	if len(v.Black.Segments)+len(v.Freeze.Segments) == 0 {
		return section{}, false
	}

	t := &table{Head: []string{"picture", "start", "end", "length"}, LinkCol: 1}
	total := map[string]float64{}

	add := func(what string, list []media.Interval) {
		for _, iv := range list {
			total[what] += iv.Length().Seconds()

			if len(t.Rows) < maxSegmentRows {
				t.Spans = append(t.Spans, spanOf(iv))
				t.Rows = append(t.Rows, []string{what, clock(iv.Start), clock(iv.End), fmt.Sprintf("%.2fs", iv.Length().Seconds())})
			}
		}
	}

	add("black", v.Black.Segments)
	add("frozen", v.Freeze.Segments)

	return section{
		Title: "Black and frozen pictures", Area: areaVideo, Table: t,
		Stats: []stat{
			{"Black", strconv.Itoa(len(v.Black.Segments)) + fmt.Sprintf(" (%.1fs)", total["black"])},
			{"Frozen", strconv.Itoa(len(v.Freeze.Segments)) + fmt.Sprintf(" (%.1fs)", total["frozen"])},
		},
	}, true
}

// lumaRange adds the darkest and brightest luma of every frame to the
// chart of the mean.
func lumaRange(
	f *analysis.FrameSeries,
	series func([]float64) *svg.Samples,
) []svg.Series {
	out := []svg.Series{{Name: "luma mean", Color: green, Samples: series(f.LumaMean), Digits: 1, Bold: true}}

	if n := len(f.PTS); len(f.LumaMin) == n && len(f.LumaMax) == n {
		out = append(out,
			svg.Series{Name: "brightest", Color: amber, Samples: series(f.LumaMax)},
			svg.Series{Name: "darkest", Color: blue, Samples: series(f.LumaMin)})
	}

	return out
}
