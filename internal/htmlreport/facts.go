package htmlreport

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eko/qc/analysis"
	"github.com/eko/qc/media"
)

// factGroup is a titled list of facts: a stream and its properties.
type factGroup struct {
	Title string
	Facts []stat
}

// add appends a fact, unless its value is unknown.
func (g *factGroup) add(
	label, value string,
) {
	if value != "" {
		g.Facts = append(g.Facts, stat{label, value})
	}
}

// areaFile is the part of the report describing the file itself.
var areaFile = area{Title: "File", Subtitle: "what the container and the streams declare", Icon: iconFile}

// fileSections describe the file: its streams, then what the analysis cost.
func fileSections(
	r *analysis.Report,
) []section {
	if r.Info == nil {
		return nil
	}

	out := []section{{Title: "Container and streams", Area: areaFile, Groups: fileFacts(r.Info)}}

	if s, ok := timingSection(r.Timings, areaFile); ok {
		out = append(out, s)
	}

	return out
}

// fileFacts lists the container and its streams.
func fileFacts(
	info *media.Info,
) []factGroup {
	file := factGroup{Title: "Container"}
	file.add("File", filepath.Base(info.Path))
	file.add("Format", info.Format)
	file.add("Length", clock(info.Duration))
	file.add("Size", positive(float64(info.Size), sizeLabel))
	file.add("Overall bitrate", positive(float64(info.BitRate), bitrateLabel))
	file.add("Starts at", positive(info.StartTime.Seconds(), func(v float64) string { return fmt.Sprintf("%.3fs", v) }))

	groups := []factGroup{file}

	for i, v := range info.Video {
		groups = append(groups, videoFacts(v, streamTitle("Video", i, len(info.Video))), colourFacts(v))
	}

	for i, a := range info.Audio {
		groups = append(groups, audioFacts(a, streamTitle("Audio", i, len(info.Audio))))
	}

	return groups
}

// streamTitle numbers a stream when there are several of its kind.
func streamTitle(
	kind string,
	i, n int,
) string {
	if n == 1 {
		return kind
	}

	return fmt.Sprintf("%s %d", kind, i+1)
}

// videoFacts lists the format of a video stream.
func videoFacts(
	v media.VideoStream,
	title string,
) factGroup {
	g := factGroup{Title: title}
	g.add("Codec", strings.TrimSpace(v.Codec+" "+v.Profile))
	g.add("Level", levelLabel(v))
	g.add("Resolution", fmt.Sprintf("%d×%d", v.Width, v.Height))
	g.add("Pixel shape", v.SampleAspect)
	g.add("Frame rate", fmt.Sprintf("%.3f fps", v.AvgFrameRate.Float()))
	g.add("Frames", positive(float64(v.FrameCount), func(n float64) string { return fmt.Sprintf("%.0f", n) }))
	g.add("Scan", v.FieldOrder)
	g.add("Pixel format", strings.TrimSpace(v.PixelFormat+" "+strings.TrimPrefix(bitDepthLabel(v.BitDepth), "· ")))
	g.add("Stream bitrate", positive(float64(v.BitRate), bitrateLabel))
	g.add("Bits per pixel", bitsPerPixel(float64(v.BitRate), v.Width, v.Height, v.AvgFrameRate.Float()))

	return g
}

// levelLabel writes the level of a stream as its specification does: 4.1
// for the 41 of H.264 and the 123 of HEVC.
func levelLabel(
	v media.VideoStream,
) string {
	const (
		h264Step = 10
		hevcStep = 30
	)

	switch {
	case v.Level <= 0:
		return ""
	case v.Codec == "h264":
		return fmt.Sprintf("%.1f", float64(v.Level)/h264Step)
	case v.Codec == "hevc":
		return fmt.Sprintf("%.1f", float64(v.Level)/hevcStep)
	}

	return strconv.Itoa(v.Level)
}

// colourFacts lists the signalled colour and dynamic range of a stream.
func colourFacts(
	v media.VideoStream,
) factGroup {
	unset := func(s string) string { return cmp.Or(s, "not signalled") }
	g := factGroup{Title: "Colour"}
	g.add("Dynamic range", string(v.HDR.DynamicRange))
	g.add("Range", unset(v.Color.Range))
	g.add("Primaries", unset(v.Color.Primaries))
	g.add("Transfer", unset(v.Color.Transfer))
	g.add("Matrix", unset(v.Color.Space))

	if m := v.HDR.MasteringDisplay; m != nil {
		g.add("Mastering display", fmt.Sprintf("%.4g–%.0f cd/m²", m.MinLuminance, m.MaxLuminance))
	}

	if l := v.HDR.ContentLightLevel; l != nil {
		g.add("MaxCLL / MaxFALL", fmt.Sprintf("%d / %d cd/m²", l.MaxCLL, l.MaxFALL))
	}

	if d := v.HDR.DolbyVision; d != nil {
		g.add("Dolby Vision", fmt.Sprintf("profile %d, level %d", d.Profile, d.Level))
	}

	if v.HDR.HDR10Plus {
		g.add("HDR10+", "dynamic metadata")
	}

	return g
}

// audioFacts lists the format of an audio stream.
func audioFacts(
	a media.AudioStream,
	title string,
) factGroup {
	g := factGroup{Title: title}
	g.add("Codec", strings.TrimSpace(a.Codec+" "+a.Profile))
	g.add("Channels", strings.TrimSpace(fmt.Sprintf("%d %s", a.Channels, a.ChannelLayout)))
	g.add("Sample rate", positive(float64(a.SampleRate), func(v float64) string { return fmt.Sprintf("%g kHz", v/1000) }))
	g.add("Sample format", a.SampleFormat)
	g.add("Bitrate", positive(float64(a.BitRate), bitrateLabel))
	g.add("Language", a.Language)

	if a.Default {
		g.add("Default track", "yes")
	}

	return g
}

// positive formats v, or is empty when it is not known.
func positive(
	v float64,
	format func(float64) string,
) string {
	if v <= 0 {
		return ""
	}

	return format(v)
}

// bitsPerPixel is the bitrate over the pixels it carries, empty when any
// is unknown.
func bitsPerPixel(
	bitrate float64,
	width, height int,
	fps float64,
) string {
	pixels := float64(width) * float64(height) * fps
	if bitrate <= 0 || pixels <= 0 {
		return ""
	}

	return fmt.Sprintf("%.3f", bitrate/pixels)
}

// timingSection tables what each stage took, longest first: stages may
// overlap, so they are not shares of a whole.
func timingSection(
	timings map[string]string,
	in area,
) (section, bool) {
	type stage struct {
		name string
		took time.Duration
	}

	var stages []stage

	for name, text := range timings {
		if took, err := time.ParseDuration(text); err == nil {
			stages = append(stages, stage{name, took})
		}
	}

	if len(stages) == 0 {
		return section{}, false
	}

	slices.SortFunc(stages, func(a, b stage) int { return cmp.Or(cmp.Compare(b.took, a.took), cmp.Compare(a.name, b.name)) })

	s := section{Title: "Processing time", Subtitle: "stages may run at the same time", Area: in}
	for _, st := range stages {
		s.Stats = append(s.Stats, stat{capitalize(st.name), st.took.String()})
	}

	return s, true
}
