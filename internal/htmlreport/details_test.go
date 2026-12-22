package htmlreport

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eko/qc/analysis"
	"github.com/eko/qc/ladder"
	"github.com/eko/qc/media"
	"github.com/eko/qc/quality"
)

func factsOf(
	groups []factGroup,
) map[string]string {
	out := map[string]string{}

	for _, g := range groups {
		for _, f := range g.Facts {
			out[g.Title+"/"+f.Label] = f.Value
		}
	}

	return out
}

func TestFileFacts(
	t *testing.T,
) {
	facts := factsOf(fileFacts(&media.Info{
		Path: "/in/a.mov", Format: "mov", Size: 2_000_000, BitRate: 8e6, Duration: media.Seconds(2),
		Video: []media.VideoStream{{
			Codec: "hevc", Profile: "Main 10", Level: 153, Width: 3840, Height: 2160, BitDepth: 10, PixelFormat: "yuv420p10le", BitRate: 7e6,
			AvgFrameRate: media.Rational{Num: 25, Den: 1},
			Color:        media.Color{Transfer: "smpte2084"},
			HDR: media.HDR{
				DynamicRange:      media.DynamicRangeHDR10,
				ContentLightLevel: &media.ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
				MasteringDisplay:  &media.MasteringDisplay{MinLuminance: 0.005, MaxLuminance: 1000},
			},
		}},
		Audio: []media.AudioStream{{Codec: "aac", Channels: 2, ChannelLayout: "stereo", SampleRate: 48000, Language: "fre", Default: true}, {Codec: "ac3"}},
	}))

	assert.Equal(t, "hevc Main 10", facts["Video/Codec"])
	assert.Equal(t, "5.1", facts["Video/Level"])
	assert.Equal(t, "0.034", facts["Video/Bits per pixel"])
	assert.Equal(t, "smpte2084", facts["Colour/Transfer"])
	assert.Equal(t, "not signalled", facts["Colour/Primaries"])
	assert.Equal(t, "1000 / 400 cd/m²", facts["Colour/MaxCLL / MaxFALL"])
	assert.Equal(t, "0.005–1000 cd/m²", facts["Colour/Mastering display"])
	assert.Equal(t, "48 kHz", facts["Audio 1/Sample rate"])
	assert.Equal(t, "ac3", facts["Audio 2/Codec"])
	assert.NotContains(t, facts, "Audio 2/Sample rate", "unknown values are left out")
}

func TestLevelLabel(
	t *testing.T,
) {
	testCases := []struct {
		codec string
		level int
		want  string
	}{
		{"h264", 41, "4.1"},
		{"hevc", 120, "4.0"},
		{"av1", 8, "8"},
		{"h264", 0, ""},
		{"h264", -99, ""},
	}

	for _, testCase := range testCases {
		t.Run(testCase.codec+" "+testCase.want, func(t *testing.T) {
			assert.Equal(t, testCase.want, levelLabel(media.VideoStream{Codec: testCase.codec, Level: testCase.level}))
		})
	}
}

func TestTimingSection(
	t *testing.T,
) {
	s, ok := timingSection(map[string]string{"probe": "20ms", "video": "1.5s", "odd": "?"}, area{})
	require.True(t, ok)
	assert.Equal(t, []stat{{"Video", "1.5s"}, {"Probe", "20ms"}}, s.Stats, "longest first, unreadable ones left out")

	_, ok = timingSection(nil, area{})
	assert.False(t, ok)
}

func TestWorstMoments(
	t *testing.T,
) {
	frame := func(at, score float64) quality.FrameScore {
		return quality.FrameScore{PTS: media.Seconds(at), Score: score}
	}

	got := worstMoments([]quality.FrameScore{frame(0, 95), frame(1, 60), frame(1.2, 61), frame(3, 70), frame(5, 91)}, 90)

	require.Len(t, got, 2, "one frame per moment, all under the mean")
	assert.InDelta(t, 60, got[0].Score, 1e-9)
	assert.InDelta(t, 70, got[1].Score, 1e-9)
}

func TestDistributionSection(
	t *testing.T,
) {
	v := &quality.Result{Mean: 80, FramesTotal: 100, Mode: quality.ModeSampled, Frames: []quality.FrameScore{{Score: 65}, {Score: 85}, {Score: 97}, {Score: 99}}}

	s, ok := distributionSection(v)
	require.True(t, ok)
	assert.Equal(t, [][]string{
		{"95", "2", "50.0%"}, {"90", "2", "50.0%"}, {"80", "1", "25.0%"}, {"70", "1", "25.0%"}, {"60", "0", "0.0%"},
	}, s.Table.Rows)
	assert.Len(t, s.Notes, 1, "a sample may miss a bad frame")

	v.FramesTotal = 4
	s, _ = distributionSection(v)
	assert.Empty(t, s.Notes)

	_, ok = distributionSection(&quality.Result{})
	assert.False(t, ok)
}

func TestDeliverySection(
	t *testing.T,
) {
	s, ok := deliverySection(sampleLadder(t, "h264"))
	require.True(t, ok)
	assert.Equal(t, []string{"1", "1920×1080", "4.90 Mb/s", "4.90×", "0.095", "2.21 GB", "10.00 Mb/s", "–"}, s.Table.Rows[0])
	assert.Equal(t, "–", s.Table.Rows[1][3], "nothing under the last rung")
	assert.Contains(t, s.Stats, stat{"All rungs together", "5.90 Mb/s"})

	_, ok = deliverySection(&ladder.Result{})
	assert.False(t, ok)
}

func TestAccuracySection(
	t *testing.T,
) {
	r := sampleLadder(t, "h264")

	s, ok := accuracySection(r)
	require.True(t, ok)
	require.Len(t, s.Table.Rows, 1, "only verified rungs")
	assert.Equal(t, []string{"-0.4", "5.00 Mb/s", "4.90 Mb/s", "-2.0%", "as planned"}, s.Table.Rows[0][4:])

	r.Rungs[0].Measured = nil
	_, ok = accuracySection(r)
	assert.False(t, ok)
}

func TestSigned(
	t *testing.T,
) {
	assert.Equal(t, "0.0%", signed(-0.04, "%"))
	assert.Equal(t, "+1.3", signed(1.26, ""))
	assert.Equal(t, "-2.0%", signed(-2, "%"))
}

func TestCodecsSection(
	t *testing.T,
) {
	h264, av1 := sampleLadder(t, "h264"), sampleLadder(t, "av1")
	for i := range av1.Rungs {
		av1.Rungs[i].Bitrate /= 2
		av1.Rungs[i].Measured, h264.Rungs[i].Measured = nil, nil
	}

	s, ok := codecsSection([]*ladder.Result{h264, av1})
	require.True(t, ok)
	require.NotNil(t, s.Table)
	assert.Equal(t, []string{"av1", "h264", "50% less", "50% less", "VMAF 80 to 95"}, s.Table.Rows[0])

	_, ok = codecsSection([]*ladder.Result{h264})
	assert.False(t, ok, "one ladder has nothing to be compared with")
}

func TestRungMetricsSkipInfinite(
	t *testing.T,
) {
	r := sampleLadder(t, "h264")
	r.Rungs[1].Measured = &ladder.Measurement{Bitrate: 1e6, VMAF: 80, Metrics: map[string]float64{quality.SeriesPSNRY: math.Inf(1)}}
	r.Rungs[0].Measured.Metrics = map[string]float64{quality.SeriesPSNRY: 40}

	_, ok := rungMetricsSection(r)
	assert.False(t, ok, "an identical picture has no finite PSNR to draw")
}

func TestShotMapIsSorted(
	t *testing.T,
) {
	data := payloads(t, string(shotMap([]analysis.ShotReport{{SIMean: 30, TIMean: 1}, {SIMean: 10, TIMean: 2}})))
	require.Len(t, data, 1)

	shots := seriesNamed(t, data[0], "shot")
	assert.Equal(t, []float64{10, 30}, shots.X.values())
	assert.Equal(t, "Shot 2", shots.Details[0].Title)
}
