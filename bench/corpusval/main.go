// Command corpusval checks how the ladder engine reads rate-quality curves
// on the titles of a corpus (qc model corpus), each encoded and scored on a
// whole grid of resolutions and CRFs: the VMAF read between the default
// probes, on straight lines and as the ladder does, against the encodes of
// the grid there. It encodes nothing and takes seconds.
//
//	go run ./bench/corpusval -codec h264 corpus.jsonl
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"text/tabwriter"

	"github.com/eko/qc/encode"
	"github.com/eko/qc/internal/stats"
	"github.com/eko/qc/ladder"
	"github.com/eko/qc/ladder/predict"
)

// ErrNoTitle is returned for a corpus without a title of the codec.
var ErrNoTitle = errors.New("no title in the corpus")

// The qualities compared: those a ladder uses.
const (
	lowestVMAF  = 30
	highestVMAF = 98
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes corpusval with args and returns the process exit code.
func run(
	args []string,
	stdout, stderr io.Writer,
) int {
	flags := flag.NewFlagSet("corpusval", flag.ContinueOnError)
	flags.SetOutput(stderr)

	name := flags.String("codec", "h264", "codec of the titles: h264, hevc or av1")
	preset := flags.String("preset", "", "preset of the titles (default: the codec's)")

	if err := flags.Parse(args); err != nil || flags.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: corpusval [-codec h264] [-preset fast] corpus.jsonl...")

		return 2
	}

	if err := validate(stdout, *name, *preset, flags.Args()); err != nil {
		fmt.Fprintln(stderr, "error:", err)

		return 1
	}

	return 0
}

// validate checks the curves of the titles of the corpora.
func validate(
	w io.Writer,
	name, preset string,
	paths []string,
) error {
	codec, err := encode.Lookup(name)
	if err != nil {
		return fmt.Errorf("codec: %w", err)
	}

	titles, err := predict.ReadCorpus(name, cmp.Or(preset, codec.DefaultPreset), paths...)
	if err != nil {
		return fmt.Errorf("corpus: %w", err)
	}

	if len(titles) == 0 {
		return ErrNoTitle
	}

	grids := make([][]ladder.Probe, len(titles))
	for i, t := range titles {
		grids[i] = gridOf(t)
	}

	fmt.Fprintf(w, "%s: %d titles\n\n", name, len(titles))

	return reportCurves(w, grids, codec.ProbeCRFs)
}

// gridOf is the encodes of a title, over its whole excerpt.
func gridOf(
	title predict.Title,
) []ladder.Probe {
	probes := make([]ladder.Probe, len(title.Points))
	for i, p := range title.Points {
		probes[i] = ladder.Probe{
			Width: p.Width, Height: p.Height, CRF: p.CRF,
			Bitrate: int64(stats.Mean(p.Bitrate)), VMAF: stats.Mean(p.VMAF),
		}
	}

	return probes
}

// byHeight groups probes by resolution, each by growing bitrate.
func byHeight(
	probes []ladder.Probe,
) map[int][]ladder.Probe {
	out := map[int][]ladder.Probe{}
	for _, p := range probes {
		out[p.Height] = append(out[p.Height], p)
	}

	for _, ps := range out {
		slices.SortFunc(ps, func(a, b ladder.Probe) int { return cmp.Compare(a.Bitrate, b.Bitrate) })
	}

	return out
}

// reportCurves prints the error of the VMAF read at the encodes of the grid
// between those at crfs.
func reportCurves(
	w io.Writer,
	grids [][]ladder.Probe,
	crfs []float64,
) error {
	var straight, curved []float64

	for _, grid := range grids {
		for _, all := range byHeight(grid) {
			lines, curves := curveErrors(all, crfs)
			straight, curved = append(straight, lines...), append(curved, curves...)
		}
	}

	fmt.Fprintf(w, "VMAF between the probes at CRF %v, against %d encodes there\n", crfs, len(curved))

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "\tbias\tmean error\tp95\tworst\t")
	writeErrors(tw, "straight lines", straight)
	writeErrors(tw, "ladder.Curve", curved)
	return tw.Flush() //nolint:wrapcheck // a write to w
}

// curveErrors are the errors of both readings at the encodes of one
// resolution that lie between those at crfs.
func curveErrors(
	all []ladder.Probe,
	crfs []float64,
) (straight, curved []float64) {
	probes := slices.DeleteFunc(slices.Clone(all), func(p ladder.Probe) bool { return !slices.Contains(crfs, p.CRF) })
	curve := ladder.NewCurve(probes)

	for _, p := range all {
		v, inside := curve.VMAFAt(float64(p.Bitrate))
		if !inside || slices.Contains(crfs, p.CRF) || p.VMAF < lowestVMAF || p.VMAF > highestVMAF {
			continue
		}

		curved = append(curved, v-p.VMAF)
		straight = append(straight, chord(probes, p.Bitrate)-p.VMAF)
	}

	return straight, curved
}

// chord is the VMAF at bitrate on the straight line, in log bitrate,
// between the two probes around it.
func chord(
	probes []ladder.Probe,
	bitrate int64,
) float64 {
	i := max(slices.IndexFunc(probes, func(p ladder.Probe) bool { return p.Bitrate >= bitrate }), 1)
	a, b := probes[i-1], probes[i]
	t := math.Log(float64(bitrate)/float64(a.Bitrate)) / math.Log(float64(b.Bitrate)/float64(a.Bitrate))

	return a.VMAF + t*(b.VMAF-a.VMAF)
}

func writeErrors(
	w io.Writer,
	name string,
	errs []float64,
) {
	sizes := make([]float64, len(errs))
	for i, e := range errs {
		sizes[i] = math.Abs(e)
	}

	slices.Sort(sizes)

	if len(sizes) == 0 {
		return
	}

	fmt.Fprintf(w, "%s\t%+.2f\t%.2f\t%.2f\t%.2f\t\n", name, stats.Mean(errs), stats.Mean(sizes), sizes[len(sizes)*95/100], sizes[len(sizes)-1])
}
