package htmlreport

import (
	"cmp"
	"fmt"
	"html/template"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/eko/qc/internal/htmlreport/svg"
	"github.com/eko/qc/ladder"
	"github.com/eko/qc/quality"
)

// areaCodecs compares the ladders of a run.
var areaCodecs = area{Title: "Codecs", Subtitle: "the ladders against each other, on the same scenes", Icon: iconLadder}

// maxDigestRows bounds the segments of the digest listed.
const maxDigestRows = 60

// deliverySection tables what storing and streaming each rung takes.
func deliverySection(
	r *ladder.Result,
) (section, bool) {
	if len(r.Rungs) == 0 {
		return section{}, false
	}

	var seconds, fps float64

	if r.Source != nil && r.Source.Info != nil {
		v, _ := r.Source.Info.PrimaryVideo()
		seconds, fps = r.Source.Info.Duration.Seconds(), v.AvgFrameRate.Float()
	}

	t := &table{Head: []string{"#", "resolution", "bitrate", "over the rung below", "bits per pixel", "one hour", "maxrate", "buffer"}}
	total := 0.0

	for i, rung := range r.Rungs {
		rate := float64(rungBitrate(rung))
		total += rate

		step := "–"
		if i+1 < len(r.Rungs) && rungBitrate(r.Rungs[i+1]) > 0 {
			step = fmt.Sprintf("%.2f×", rate/float64(rungBitrate(r.Rungs[i+1])))
		}

		t.Rows = append(t.Rows, []string{
			strconv.Itoa(i + 1), fmt.Sprintf("%d×%d", rung.Width, rung.Height), bitrateLabel(rate), step,
			cmp.Or(bitsPerPixel(rate, rung.Width, rung.Height, fps), "–"), sizeLabel(rate * secondsPerHour / bitsPerByte),
			bitrateLabel(float64(rung.MaxRate)), cmp.Or(positive(float64(rung.BufSize)/bitsPerByte, sizeLabel), "–"),
		})
	}

	s := section{
		Title: "Storage and delivery", Subtitle: "what each rung weighs, at its measured bitrate when it was verified", Table: t,
		Stats: []stat{
			{"All rungs together", bitrateLabel(total)},
			{"One hour, every rung", sizeLabel(total * secondsPerHour / bitsPerByte)},
		},
	}

	if seconds > 0 && len(r.Sources) < 2 {
		s.Stats = append(s.Stats, stat{"This title, every rung", sizeLabel(total * seconds / bitsPerByte)})
	}

	return s, true
}

// accuracySection compares what the curves predicted with what the
// verification encodes measured.
func accuracySection(
	r *ladder.Result,
) (section, bool) {
	t := &table{Head: []string{"#", "resolution", "predicted VMAF", "measured VMAF", "gap", "predicted bitrate", "measured bitrate", "bitrate gap", "CRF"}}
	worst := 0.0

	for i, rung := range r.Rungs {
		m := rung.Measured
		if m == nil {
			continue
		}

		gap := m.VMAF - rung.PredictedVMAF
		worst = max(worst, math.Abs(gap))

		rateGap := "–"
		if rung.Bitrate > 0 {
			rateGap = signed((float64(m.Bitrate)/float64(rung.Bitrate)-1)*100, "%")
		}

		crf := "as planned"
		if rung.Calibrated {
			crf = "corrected"
		}

		t.Rows = append(t.Rows, []string{
			strconv.Itoa(i + 1), fmt.Sprintf("%d×%d", rung.Width, rung.Height), predictedLabel(rung), m.VMAFLabel(), signed(gap, ""),
			bitrateLabel(float64(rung.Bitrate)), bitrateLabel(float64(m.Bitrate)), rateGap, crf,
		})
	}

	if len(t.Rows) == 0 {
		return section{}, false
	}

	return section{
		Title: "Prediction check", Subtitle: "the plan against the verification encodes", Table: t,
		Stats: []stat{{"Largest VMAF gap", fmt.Sprintf("%.1f", worst)}, {"Rungs verified", fmt.Sprintf("%d / %d", len(t.Rows), len(r.Rungs))}},
	}, true
}

// signed writes a gap with its sign, and none when it rounds to zero.
func signed(
	v float64,
	unit string,
) string {
	const tenth = 10
	if v = math.Round(v*tenth) / tenth; v == 0 {
		return "0.0" + unit
	}

	return fmt.Sprintf("%+.1f%s", v, unit)
}

// rungMetricsSection charts the other metrics of the verified rungs over
// their bitrate, one chart each: they have no scale in common.
func rungMetricsSection(
	r *ladder.Result,
) (section, bool) {
	series, _ := rungExtras(r.Rungs)

	var charts []template.HTML

	for _, name := range series {
		info := quality.DescribeSeries(name)
		samples := &svg.Samples{}
		low, high := math.Inf(1), math.Inf(-1)

		for i := len(r.Rungs) - 1; i >= 0; i-- {
			rung := r.Rungs[i]
			if rung.Measured == nil {
				continue
			}

			v, ok := rung.Measured.Metrics[name]
			if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}

			low, high = min(low, v), max(high, v)
			samples.X, samples.Y = append(samples.X, float64(rung.Measured.Bitrate)), append(samples.Y, v)
			samples.Details = append(samples.Details, svg.Detail{
				Title: fmt.Sprintf("Rung %d · %d×%d", i+1, rung.Width, rung.Height),
				Fields: []svg.Field{
					{Label: info.ShortLabel(), Value: info.Format(v)}, {Label: "VMAF", Value: fmt.Sprintf("%.1f", rung.Measured.VMAF)},
					{Label: "bitrate", Value: bitrateLabel(float64(rung.Measured.Bitrate))},
				},
			})
		}

		if len(samples.X) < 2 {
			continue
		}

		bottom, top := metricRange(info, low, high)
		charts = append(charts, svg.Chart{
			Title: labelUnit(info), Width: halfWidth, Height: metricChartHeight,
			Series: []svg.Series{
				{Name: info.ShortLabel(), Color: blue, Points: samples.Points(), NoTip: true, NoLegend: true},
				{Name: info.ShortLabel(), Color: blue, Samples: samples, Markers: true, NoLegend: true, Digits: info.Decimals},
			},
			LogX: true, YMin: math.Floor(bottom), YMax: math.Ceil(top), X: svg.UnitBitrate, Y: svg.UnitNumber, Nearest: true,
		}.HTML())
	}

	if len(charts) == 0 {
		return section{}, false
	}

	return section{
		Title: "Other metrics of the rungs", Subtitle: "each on its own scale, over the measured bitrate",
		Charts: []template.HTML{figureRow(charts...)},
	}, true
}

// probesSection tables every probe: the measures behind the curves.
func probesSection(
	r *ladder.Result,
) (section, bool) {
	if len(r.Probes) == 0 {
		return section{}, false
	}

	probes := slices.Clone(r.Probes)
	slices.SortStableFunc(probes, func(a, b ladder.Probe) int {
		return cmp.Or(cmp.Compare(b.Height, a.Height), cmp.Compare(a.CRF, b.CRF))
	})

	t := &table{Head: []string{"resolution", "CRF", "bitrate", "VMAF", "±", "origin", "encode CPU"}}

	for _, p := range probes {
		origin := "measured"

		switch {
		case p.Predicted:
			origin = "predicted"
		case p.Extra:
			origin = "measured, extra"
		}

		t.Rows = append(t.Rows, []string{
			fmt.Sprintf("%d×%d", p.Width, p.Height), fmt.Sprintf("%.1f", p.CRF), bitrateLabel(float64(p.Bitrate)), fmt.Sprintf("%.2f", p.VMAF),
			fmt.Sprintf("%.2f", p.HalfWidth), origin, cmp.Or(positive(p.EncodeCPU, func(v float64) string { return fmt.Sprintf("%.1fs", v) }), "–"),
		})
	}

	return section{Title: "Probe encodes", Subtitle: "every measure behind the curves", Table: t, Collapsed: true}, true
}

// settingsSection says how the ladder was built: what was asked, on which
// scenes, with how many encodes.
func settingsSection(
	r *ladder.Result,
) section {
	asked := factGroup{Title: "What was asked"}
	c := r.Constraints
	asked.add("Top VMAF", positive(c.TopVMAF, compactNumber))
	asked.add("Lowest VMAF", positive(c.MinVMAF, compactNumber))
	asked.add("VMAF between rungs", positive(c.Step, compactNumber))
	asked.add("Most rungs", positive(float64(c.MaxRungs), compactNumber))
	asked.add("Rungs", positive(float64(c.Rungs), compactNumber))
	asked.add("Lowest bitrate", positive(float64(c.MinBitrate), bitrateLabel))
	asked.add("Highest bitrate", positive(float64(c.MaxBitrate), bitrateLabel))
	asked.add("Energy tolerance", positive(c.EnergyTolerance, func(v float64) string { return compactNumber(v) + " VMAF" }))
	asked.add("Shape", string(r.Shape))

	encoder := factGroup{Title: "Encoder"}
	encoder.add("Codec", r.Codec.Name)
	encoder.add("Encoder", r.Codec.Encoder)
	encoder.add("Preset", r.Preset)
	encoder.add("Probe preset", r.Probing.ProbePreset)
	encoder.add("Keyframe interval", positive(float64(r.GOP), func(v float64) string { return plural(int(v), "frame") }))
	encoder.add("Depth", fmt.Sprintf("%d-bit", cmp.Or(r.BitDepth, defaultDepth)))

	digest := factGroup{Title: "Scenes encoded"}
	digest.add("Length", positive(r.Digest.Duration.Seconds(), func(v float64) string { return fmt.Sprintf("%.1fs", v) }))
	digest.add("Share of the title", positive(r.Digest.Share, func(v float64) string { return fmt.Sprintf("%.1f%%", v*100) }))
	digest.add("Picked", strings.TrimPrefix(samplingNote(r.Digest.Sampling), ", "))

	if x := r.Digest.Complexity; x != nil {
		digest.add("Detail (SI), scenes / title", fmt.Sprintf("%.1f / %.1f", x.SI, x.TitleSI))
		digest.add("Motion (TI), scenes / title", fmt.Sprintf("%.1f / %.1f", x.TI, x.TitleTI))
	}

	probing := factGroup{Title: "Probing"}
	probing.add("Mode", string(cmp.Or(r.Probing.Mode, ladder.ProbingFixed)))
	probing.add("Encodes", strconv.Itoa(r.ProbeEncodes()))
	probing.add("Budget", positive(float64(r.Probing.Budget), compactNumber))
	probing.add("Rounds", positive(float64(r.Probing.Rounds), compactNumber))
	probing.add("Challengers", positive(float64(r.Probing.Challengers), compactNumber))

	if r.Probing.Mode == ladder.ProbingAdaptive {
		probing.add("Stopped because", map[bool]string{true: "every rung was known well enough", false: "the budget was spent"}[r.Probing.Converged])
	}

	s := section{
		Title: "How it was built", Subtitle: "settings, scenes and probing", Table: digestTable(r), Collapsed: true,
		Groups: slices.DeleteFunc([]factGroup{asked, encoder, digest, probing}, func(g factGroup) bool { return len(g.Facts) == 0 }),
	}

	if t, ok := timingSection(r.Timings, area{}); ok {
		times := factGroup{Title: "Time", Facts: t.Stats}
		s.Groups = append(s.Groups, times)
	}

	return s
}

// defaultDepth is the depth of a ladder that names none.
const defaultDepth = 8

// digestTable lists the scenes the ladder was measured on.
func digestTable(
	r *ladder.Result,
) *table {
	if len(r.Sources) > 1 || len(r.Digest.Segments) == 0 {
		return nil
	}

	t := &table{Head: []string{"scene", "start", "end", "length"}, LinkCol: 1}
	for i, iv := range r.Digest.Segments[:min(len(r.Digest.Segments), maxDigestRows)] {
		t.Spans = append(t.Spans, spanOf(iv))
		t.Rows = append(t.Rows, []string{strconv.Itoa(i + 1), clock(iv.Start), clock(iv.End), fmt.Sprintf("%.2fs", iv.Length().Seconds())})
	}

	return t
}

// energyBars compares the encode cost of the rungs.
func energyBars(
	r *ladder.Result,
) []template.HTML {
	var (
		bars    []svg.Bar
		highest float64
	)

	for _, rung := range r.Rungs {
		if rung.Encode != nil {
			highest = max(highest, rung.Encode.CPUHours)
		}
	}

	// The axis counts in the unit of its labels, for round ticks.
	perHour := axisUnits(highest)

	for i, rung := range r.Rungs {
		if rung.Encode != nil && rung.Encode.CPUHours > 0 {
			bars = append(bars, svg.Bar{Label: fmt.Sprintf("%d · %d×%d", i+1, rung.Width, rung.Height), Value: rung.Encode.CPUHours * perHour, Text: coreHours(rung.Encode.CPUHours), Color: aqua})
		}
	}

	if len(bars) < 2 {
		return nil
	}

	return []template.HTML{svg.Bars{Title: "Encoding time of the whole title, per rung", Width: chartWidth, Bars: bars, Format: func(v float64) string { return coreHours(v / perHour) }}.HTML()}
}

// axisUnits is how many of the unit coreHours writes highest in make an
// hour: seconds, minutes or hours.
func axisUnits(
	highest float64,
) float64 {
	switch {
	case highest*minutesPerHour < 1:
		return secondsPerHour
	case highest < 1:
		return minutesPerHour
	}

	return 1
}

// codecsSection draws the ladders of a run on one chart and tables their
// bitrates at equal quality.
func codecsSection(
	ladders []*ladder.Result,
) (section, bool) {
	if len(ladders) < 2 {
		return section{}, false
	}

	var series []svg.Series

	lowest := float64(maxVMAF)

	for i, l := range ladders {
		samples := &svg.Samples{}

		for n := len(l.Rungs) - 1; n >= 0; n-- {
			rung := l.Rungs[n]
			score := rungVMAF(rung)
			lowest = min(lowest, score)
			samples.X, samples.Y = append(samples.X, float64(rungBitrate(rung))), append(samples.Y, score)
			samples.Details = append(samples.Details, svg.Detail{
				Title: fmt.Sprintf("%s rung %d · %d×%d", l.Codec.Name, n+1, rung.Width, rung.Height),
				Fields: []svg.Field{
					{Label: "bitrate", Value: bitrateLabel(float64(rungBitrate(rung)))}, {Label: "VMAF", Value: fmt.Sprintf("%.1f", score)},
					{Label: "CRF", Value: fmt.Sprintf("%.1f", rung.CRF)},
				},
			})
		}

		if len(samples.X) == 0 {
			continue
		}

		color := palette[i%len(palette)]
		series = append(series,
			svg.Series{Name: l.Codec.Name, Color: color, Points: samples.Points(), NoTip: true},
			svg.Series{Name: l.Codec.Name + " rung", Key: l.Codec.Name, Color: color, Samples: samples, Markers: true, NoLegend: true, Digits: 1})
	}

	if len(series) == 0 {
		return section{}, false
	}

	return section{
		Title: "Ladders compared", Subtitle: "further left is cheaper, further up is better", Area: areaCodecs, Table: ratesTable(ladders),
		Charts: []template.HTML{svg.Chart{
			Title: "Rungs of every ladder", Width: chartWidth, Height: ladderChartHeight, Series: series, LogX: true, YMin: floor10(lowest), YMax: maxVMAF,
			X: svg.UnitBitrate, Y: svg.UnitNumber, Nearest: true,
		}.HTML()},
		Method: []string{"Bitrates are compared at equal VMAF, over the qualities both ladders reach, the logarithm of the bitrate read linearly between two rungs."},
	}, true
}

// ratesTable compares every ladder with the first one.
func ratesTable(
	ladders []*ladder.Result,
) *table {
	t := &table{Head: []string{"ladder", "against", "bitrate at the top", "on average", "compared over"}}

	for _, l := range ladders[1:] {
		gap, ok := ladder.CompareRates(ladders[0], l)
		if !ok {
			continue
		}

		t.Rows = append(t.Rows, []string{
			l.Codec.Name, ladders[0].Codec.Name, rateShare(gap.Top), rateShare(gap.Mean), fmt.Sprintf("VMAF %.0f to %.0f", gap.Low, gap.VMAF),
		})
	}

	if len(t.Rows) == 0 {
		return nil
	}

	return t
}
