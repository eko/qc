package ladder

import (
	"github.com/eko/qc/quality"
)

// bandingLimitedShare is the share of banded frames from which a rung is
// reported as banding-limited: isolated frames over the CAMBI threshold
// (a dark fade, a sky) do not make a rendition banded.
const bandingLimitedShare = 0.05

// Margins beyond which VMAF and another metric are considered to order two rungs
// differently: well above the sampling noise of either measurement (a rung
// is scored at about ±1 VMAF), so only real disagreements are reported.
const (
	rankVMAFMargin  = 2.0 // VMAF points
	rankXPSNRMargin = 0.5 // dB
	// rankSSIMULACRA2Margin is a fifth of the step between two quality
	// levels of its scale (70 high, 80 very high).
	rankSSIMULACRA2Margin = 2.0
)

// secondOpinions are the metrics compared with VMAF, and their margins.
var secondOpinions = []struct {
	series string
	margin float64
}{
	{series: quality.SeriesXPSNRY, margin: rankXPSNRMargin},
	{series: quality.SeriesSSIMULACRA2, margin: rankSSIMULACRA2Margin},
}

// RankConflict is a pair of verified rungs that VMAF and another metric
// (XPSNR or SSIMULACRA2) order differently: VMAF scores Higher clearly above
// Lower while the other scores it clearly below. It usually marks a
// resolution trade-off VMAF rewards more than the other (upscaled low
// resolutions, sharpening), and is worth a look before trusting the ladder's
// order.
type RankConflict struct {
	// Higher and Lower index Result.Rungs.
	Higher, Lower int
	// VMAF is the score of Higher then Lower.
	VMAF [2]float64
	// Series is the metric that disagrees (quality.SeriesXPSNRY or
	// SeriesSSIMULACRA2), and Scores its values on Higher then Lower.
	Series string
	Scores [2]float64
	// XPSNR is Scores when XPSNR is the metric that disagrees.
	XPSNR [2]float64
}

// RankConflicts returns the pairs of verified rungs that VMAF orders
// differently, beyond noise, from XPSNR (luma) or SSIMULACRA2: one per pair
// and metric. It needs those metrics on the rungs (Options.Metrics).
func RankConflicts(
	rungs []Rung,
) []RankConflict {
	var out []RankConflict

	for i := range rungs {
		for j := range rungs {
			a, b := rungs[i].Measured, rungs[j].Measured
			if i == j || a == nil || b == nil {
				continue
			}

			if a.VMAF-b.VMAF < rankVMAFMargin {
				continue
			}

			for _, conflict := range disagreements(a, b) {
				conflict.Higher, conflict.Lower = i, j
				out = append(out, conflict)
			}
		}
	}

	return out
}

// disagreements are the metrics scoring a clearly below b.
func disagreements(
	a, b *Measurement,
) []RankConflict {
	var out []RankConflict

	for _, m := range secondOpinions {
		va, okA := a.Metrics[m.series]
		vb, okB := b.Metrics[m.series]

		if !okA || !okB || vb-va < m.margin {
			continue
		}

		c := RankConflict{VMAF: [2]float64{a.VMAF, b.VMAF}, Series: m.series, Scores: [2]float64{va, vb}}
		if m.series == quality.SeriesXPSNRY {
			c.XPSNR = c.Scores
		}

		out = append(out, c)
	}

	return out
}

// BandedRungs returns the indices of the verified rungs with visible banding
// (CAMBI above quality.BandingThreshold) on at least 5% of their scored
// frames: their quality is limited by banding, which more bits at the same
// bit depth fix poorly and 10-bit encodes fix better.
func BandedRungs(
	rungs []Rung,
) []int {
	var out []int

	for i, r := range rungs {
		if r.Measured != nil && r.Measured.BandedShare() >= bandingLimitedShare {
			out = append(out, i)
		}
	}

	return out
}
