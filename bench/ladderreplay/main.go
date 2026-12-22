// Command ladderreplay replays the ladder engine on an exhaustive
// rate-quality grid instead of encoding: every encode the engine asks for
// is answered from the grid (interpolated in CRF), then the rungs are
// checked against the grid's own optimum. A build takes milliseconds, so
// probing modes and engine changes can be compared on several titles'
// grids, with the sampling error of real measurements added on demand
// (-bias, a level shared by the sampled measurements; -noise, per
// measurement).
//
// The grids are ladderval's measurement caches (-cache), files of "codec
// height crf bitrate vmaf" lines, or corpora of qc model corpus (.jsonl):
// every title of a corpus is replayed, and their average printed.
//
//	go run ./bench/ladderreplay [-codec h264] [-probing fixed,adaptive] [-top-vmaf 95]
//		[-bias -0.8] [-noise 0.5] [-runs 20] grid.json...
package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/eko/qc/analysis"
	"github.com/eko/qc/bitstream"
	"github.com/eko/qc/encode"
	"github.com/eko/qc/internal/stats"
	"github.com/eko/qc/ladder"
	"github.com/eko/qc/ladder/predict"
	"github.com/eko/qc/media"
	"github.com/eko/qc/quality"
)

var (
	// ErrNoGrid is returned for a grid without any measurement of a height.
	ErrNoGrid = errors.New("no grid measurement")
	// ErrChunks is returned for chunked encodes (per-shot rungs), which a
	// grid of whole encodes cannot answer.
	ErrChunks = errors.New("chunked encodes are not replayed")
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// options are the command-line settings.
type options struct {
	codec   string
	probing []ladder.Probing
	topVMAF float64
	bias    float64
	noise   float64
	runs    int
	preset  string
	verbose bool
	paths   []string
}

// run executes ladderreplay with args and returns the process exit code.
func run(
	args []string,
	stdout, stderr io.Writer,
) int {
	opts, err := parseArgs(args, stderr)
	if err != nil {
		return 2
	}

	for _, path := range opts.paths {
		replay := replayFile
		if strings.HasSuffix(path, ".jsonl") {
			replay = replayCorpus
		}

		if err := replay(stdout, path, opts); err != nil {
			fmt.Fprintln(stderr, "error:", err)

			return 1
		}
	}

	return 0
}

// parseArgs reads the command line.
func parseArgs(
	args []string,
	stderr io.Writer,
) (options, error) {
	flags := flag.NewFlagSet("ladderreplay", flag.ContinueOnError)
	flags.SetOutput(stderr)

	var opts options

	probing := flags.String("probing", "fixed,adaptive", "probing modes to replay")
	flags.StringVar(&opts.codec, "codec", "", "codec of line grids (h264, hevc, av1); caches name theirs")
	flags.Float64Var(&opts.topVMAF, "top-vmaf", 95, "quality of the top rung")
	flags.Float64Var(&opts.bias, "bias", 0, "VMAF added to every sampled measurement (the shared error of the sampled frames)")
	flags.Float64Var(&opts.noise, "noise", 0, "standard deviation of the VMAF error of each sampled measurement")
	flags.IntVar(&opts.runs, "runs", 1, "replays per mode (with -noise, each with its own draws)")
	flags.StringVar(&opts.preset, "preset", "", "preset of the titles of a corpus (default: the codec's)")
	flags.BoolVar(&opts.verbose, "v", false, "list the rungs of the first replay of each mode")

	if err := flags.Parse(args); err != nil {
		return options{}, err //nolint:wrapcheck // the flag package reports it
	}

	for _, p := range strings.Split(*probing, ",") {
		mode, err := ladder.ParseProbing(strings.TrimSpace(p))
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)

			return options{}, err
		}

		opts.probing = append(opts.probing, mode)
	}

	opts.paths = flags.Args()
	if len(opts.paths) == 0 {
		fmt.Fprintln(stderr, "usage: ladderreplay [flags] grid...")
		flags.PrintDefaults()

		return options{}, flag.ErrHelp
	}

	return opts, nil
}

// replayFile replays every probing mode on the grid at path.
func replayFile(
	w io.Writer,
	path string,
	opts options,
) error {
	g, err := loadGrid(path, opts.codec)
	if err != nil {
		return err
	}

	fmt.Fprintf(w, "== %s (%s, top VMAF %.0f, bias %+.2f, noise %.2f)\n", path, g.codec, opts.topVMAF, opts.bias, opts.noise)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, summaryHead)

	for _, mode := range opts.probing {
		s, err := replayMode(w, g, mode, opts)
		if err != nil {
			return err
		}

		s.write(tw, mode)
	}

	return tw.Flush() //nolint:wrapcheck // a write to w
}

// replayCorpus replays every probing mode on every title of the corpus at
// path, and prints the average of each mode.
func replayCorpus(
	w io.Writer,
	path string,
	opts options,
) error {
	codec, err := encode.Lookup(opts.codec)
	if err != nil {
		return fmt.Errorf("a corpus needs -codec: %w", err)
	}

	titles, err := predict.ReadCorpus(opts.codec, cmp.Or(opts.preset, codec.DefaultPreset), path)
	if err != nil {
		return fmt.Errorf("read corpus: %w", err)
	}

	if len(titles) == 0 {
		return fmt.Errorf("%s: %w", path, ErrNoGrid)
	}

	fmt.Fprintf(w, "== %s: %d titles (%s, top VMAF %.0f, bias %+.2f, noise %.2f)\n", path, len(titles), opts.codec, opts.topVMAF, opts.bias, opts.noise)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, summaryHead)

	for _, mode := range opts.probing {
		summaries := make([]summary, len(titles))

		for i, title := range titles {
			if summaries[i], err = replayMode(w, titleGrid(title), mode, opts); err != nil {
				return fmt.Errorf("%s: %w", title.Name, err)
			}
		}

		average(summaries).write(tw, mode)
	}

	return tw.Flush() //nolint:wrapcheck // a write to w
}

// titleGrid is the grid of a title of a corpus, over its whole excerpt.
func titleGrid(
	title predict.Title,
) *grid {
	g := &grid{codec: title.Codec, width: map[int]int{}, points: map[int][]point{}}
	for _, p := range title.Points {
		g.add(p.Width, p.Height, p.CRF, stats.Mean(p.Bitrate), stats.Mean(p.VMAF))
	}

	g.index()

	return g
}

// summary averages the checks of the replays of one mode.
type summary struct {
	encodes, meanOverhead, worstOverhead, topVMAF, prediction, offOptimum, unchecked float64
}

// summaryHead names the columns summary.write fills.
const summaryHead = "probing\tencodes\tmean overhead\tworst overhead\ttop VMAF\toff prediction\toff-optimum rungs\toutside the grid\t"

func (s summary) write(
	w io.Writer,
	mode ladder.Probing,
) {
	fmt.Fprintf(w, "%s\t%.2f\t%+.1f%%\t%+.1f%%\t%.2f\t%.2f\t%.1f\t%.1f\t\n",
		mode, s.encodes, 100*s.meanOverhead, 100*s.worstOverhead, s.topVMAF, s.prediction, s.offOptimum, s.unchecked)
}

// average is the mean of the summaries of several titles.
func average(
	all []summary,
) summary {
	var (
		out  summary
		tops []float64
	)

	n := float64(len(all))
	for _, s := range all {
		out.encodes += s.encodes / n
		out.meanOverhead += s.meanOverhead / n
		out.worstOverhead += s.worstOverhead / n

		// A top rung outside the grid has no quality to average.
		if s.topVMAF > 0 {
			tops = append(tops, s.topVMAF)
		}

		out.prediction += s.prediction / n
		out.offOptimum += s.offOptimum / n
		out.unchecked += s.unchecked / n
	}

	out.topVMAF = stats.Mean(tops)

	return out
}

// replayMode builds opts.runs ladders in mode and averages their checks.
func replayMode(
	w io.Writer,
	g *grid,
	mode ladder.Probing,
	opts options,
) (summary, error) {
	replays := make([]summary, opts.runs)

	for run := range replays {
		lab := newLab(g, opts.bias, opts.noise, uint64(run+1))
		engine := ladder.NewEngine(lab, lab, lab)

		res, err := engine.Build(context.Background(), sourcePath, ladder.Options{
			Codec: g.codec, Probing: mode, Heights: g.heights(),
			Constraints: ladder.Constraints{TopVMAF: opts.topVMAF}, WorkDir: os.TempDir(),
		})
		if err != nil {
			return summary{}, fmt.Errorf("%s: %w", mode, err)
		}

		if opts.verbose && run == 0 {
			g.describe(w, mode, res.Rungs)
		}

		c := g.check(res.Rungs)
		replays[run] = summary{
			encodes: float64(lab.encodes), meanOverhead: c.meanOverhead, worstOverhead: c.worstOverhead,
			topVMAF: c.topVMAF, prediction: c.prediction, offOptimum: float64(c.offOptimum), unchecked: float64(c.unchecked),
		}
	}

	return average(replays), nil
}

// point is one grid measurement.
type point struct {
	crf, bitrate, vmaf float64
}

// grid holds the measurements of every height, by increasing CRF.
type grid struct {
	codec  string
	width  map[int]int
	points map[int][]point
	// curves read the points of each height as the ladder does: straight
	// lines between them would be under the encodes they stand for.
	curves map[int]ladder.Curve
}

// index sorts the points and draws their curves, once they are all added.
func (g *grid) index() {
	g.curves = map[int]ladder.Curve{}

	for h, points := range g.points {
		slices.SortFunc(points, func(a, b point) int { return cmp.Compare(a.crf, b.crf) })

		probes := make([]ladder.Probe, len(points))
		for i, p := range points {
			probes[i] = ladder.Probe{Width: g.width[h], Height: h, CRF: p.crf, Bitrate: int64(p.bitrate), VMAF: p.vmaf}
		}

		g.curves[h] = ladder.NewCurve(probes)
	}
}

// cacheFile is ladderval's measurement cache.
type cacheFile struct {
	Codec   string                  `json:"codec"`
	Entries map[string]ladder.Probe `json:"entries"`
}

// loadGrid reads a ladderval cache, or a file of "codec height crf bitrate
// vmaf" lines of codec.
func loadGrid(
	path, codec string,
) (*grid, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read grid: %w", err)
	}

	g := &grid{codec: codec, width: map[int]int{}, points: map[int][]point{}}

	var cache cacheFile
	if json.Unmarshal(data, &cache) == nil && len(cache.Entries) > 0 {
		g.codec = cache.Codec

		for key, p := range cache.Entries {
			// Only the uncapped grid: rung checks are VBV-capped.
			if strings.Contains(key, "/max0/") {
				g.add(p.Width, p.Height, p.CRF, float64(p.Bitrate), p.VMAF)
			}
		}
	} else if err := g.readLines(data); err != nil {
		return nil, err
	}

	g.index()

	if len(g.points) == 0 {
		return nil, fmt.Errorf("%s: %w", path, ErrNoGrid)
	}

	return g, nil
}

// readLines reads "codec height crf bitrate vmaf" lines of g's codec.
func (g *grid) readLines(
	data []byte,
) error {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))

	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		if len(f) != 5 || f[0] != g.codec {
			continue
		}

		h, err1 := strconv.Atoi(f[1])
		crf, err2 := strconv.ParseFloat(f[2], 64)
		bitrate, err3 := strconv.ParseFloat(f[3], 64)
		vmaf, err4 := strconv.ParseFloat(f[4], 64)

		if err := errors.Join(err1, err2, err3, err4); err != nil {
			return fmt.Errorf("grid line %q: %w", scanner.Text(), err)
		}

		// Widths of a 16:9 source, even.
		g.add(int(math.Round(float64(h)*16/9/2))*2, h, crf, bitrate, vmaf)
	}

	return scanner.Err() //nolint:wrapcheck // reading a string
}

func (g *grid) add(
	width, height int,
	crf, bitrate, vmaf float64,
) {
	g.width[height] = width
	g.points[height] = append(g.points[height], point{crf, bitrate, vmaf})
}

// heights are the grid's heights, highest first.
func (g *grid) heights() []int {
	out := make([]int, 0, len(g.points))
	for h := range g.points {
		out = append(out, h)
	}

	slices.Sort(out)
	slices.Reverse(out)

	return out
}

// at is the bitrate and VMAF of an encode at height and crf: the logarithm
// of the bitrate is linear in CRF between grid points and the VMAF is read
// there on the curve; both extend along the edge segments.
func (g *grid) at(
	height int,
	crf float64,
) (float64, float64, error) {
	ps := g.points[height]
	if len(ps) < 2 {
		return 0, 0, fmt.Errorf("%dp: %w", height, ErrNoGrid)
	}

	i := 1
	for i < len(ps)-1 && ps[i].crf < crf {
		i++
	}

	a, b := ps[i-1], ps[i]
	t := (crf - a.crf) / (b.crf - a.crf)
	bitrate := math.Exp(math.Log(a.bitrate) + t*(math.Log(b.bitrate)-math.Log(a.bitrate)))

	if v, ok := g.curves[height].VMAFAt(bitrate); ok {
		return bitrate, v, nil
	}

	return bitrate, min(100, a.vmaf+t*(b.vmaf-a.vmaf)), nil
}

// covers reports whether crf lies within the grid of height.
func (g *grid) covers(
	height int,
	crf float64,
) bool {
	ps := g.points[height]

	return len(ps) > 1 && crf >= ps[0].crf && crf <= ps[len(ps)-1].crf
}

// vmafAt is the grid VMAF of height at bitrate, false outside its range.
func (g *grid) vmafAt(
	height int,
	bitrate float64,
) (float64, bool) {
	return g.curves[height].VMAFAt(bitrate)
}

// envelope is the best grid VMAF at bitrate over every height.
func (g *grid) envelope(
	bitrate float64,
) (float64, int) {
	best, height := math.Inf(-1), 0

	for h := range g.points {
		if v, ok := g.vmafAt(h, bitrate); ok && v > best {
			best, height = v, h
		}
	}

	return best, height
}

// bitrateFor is the lowest bitrate at which the envelope reaches vmaf,
// within the grid's bitrates (its highest when the grid never reaches it).
func (g *grid) bitrateFor(
	vmaf float64,
) float64 {
	lowest, highest := math.Inf(1), 0.0

	for _, ps := range g.points {
		for _, p := range ps {
			lowest, highest = min(lowest, p.bitrate), max(highest, p.bitrate)
		}
	}

	lo, hi := math.Log(lowest), math.Log(highest)

	for range 80 {
		mid := (lo + hi) / 2
		if v, _ := g.envelope(math.Exp(mid)); v >= vmaf {
			hi = mid
		} else {
			lo = mid
		}
	}

	return min(math.Exp(hi), highest)
}

// describe lists the rungs of a replay placed on the grid.
func (g *grid) describe(
	w io.Writer,
	mode ladder.Probing,
	rungs []ladder.Rung,
) {
	for _, r := range rungs {
		bitrate, vmaf, _ := g.at(r.Height, r.CRF)
		need := g.bitrateFor(vmaf)
		_, h := g.envelope(need)
		fmt.Fprintf(w, "  %s %4dp crf %4.1f: %6.0f kb/s VMAF %5.2f (predicted %5.2f); optimum %4dp at %6.0f kb/s (%+.1f%%)\n",
			mode, r.Height, r.CRF, bitrate/1000, vmaf, r.PredictedVMAF, h, need/1000, 100*(bitrate/need-1))
	}
}

// checks are the rungs' distances to the grid's optimum.
type checks struct {
	meanOverhead, worstOverhead, topVMAF float64
	// prediction is the mean distance of the rungs' VMAF to their
	// predictions.
	prediction float64
	// offOptimum counts the rungs whose resolution is not the optimum's at
	// their quality; unchecked those outside the grid, which cannot be
	// placed on it.
	offOptimum, unchecked int
}

// check places every rung on the grid (its resolution and CRF) and measures
// the bitrate it costs over the grid's optimum at the same quality.
func (g *grid) check(
	rungs []ladder.Rung,
) checks {
	var (
		c       checks
		checked int
	)

	for i, r := range rungs {
		bitrate, vmaf, err := g.at(r.Height, r.CRF)
		if err != nil || !g.covers(r.Height, r.CRF) {
			c.unchecked++

			continue
		}

		if i == 0 {
			c.topVMAF = vmaf
		}

		need := g.bitrateFor(vmaf)
		overhead := bitrate/need - 1
		c.meanOverhead += overhead
		c.prediction += math.Abs(vmaf - r.PredictedVMAF)
		c.worstOverhead = max(c.worstOverhead, overhead)
		checked++

		if _, h := g.envelope(need); h != r.Height {
			c.offOptimum++
		}
	}

	c.meanOverhead /= float64(max(checked, 1))
	c.prediction /= float64(max(checked, 1))

	return c
}

// sourcePath is the replayed title.
const sourcePath = "/title/source.mov"

// replayDuration is the replayed title's duration: a digest of it is the
// title itself (the grid's measurements).
const replayDuration = 40

// lab answers the engine's ports from a grid.
type lab struct {
	grid        *grid
	bias, noise float64

	mu      sync.Mutex
	rng     *rand.Rand
	params  map[string]encode.Params
	encodes int
	digest  *analysis.Report
}

func newLab(
	g *grid,
	bias, noise float64,
	seed uint64,
) *lab {
	return &lab{
		grid: g, bias: bias, noise: noise,
		rng:    rand.New(rand.NewPCG(seed, 0)), //nolint:gosec // simulation draws
		params: map[string]encode.Params{},
		digest: &analysis.Report{Info: &media.Info{Path: "digest", Duration: media.Seconds(replayDuration)}},
	}
}

// Analyze returns the source's inspection, or the digest's.
func (l *lab) Analyze(
	_ context.Context,
	path string,
	_ analysis.Options,
) (*analysis.Report, error) {
	if path != sourcePath {
		return l.digest, nil
	}

	top := l.grid.heights()[0]
	rate := media.Rational{Num: 25, Den: 1}

	return &analysis.Report{Info: &media.Info{
		Path: sourcePath, Duration: media.Seconds(replayDuration),
		Video: []media.VideoStream{{
			Width: l.grid.width[top], Height: top, BitDepth: 8,
			FrameRate: rate, AvgFrameRate: rate, Duration: media.Seconds(replayDuration),
		}},
	}}, nil
}

// Compare answers from the grid, with the bias and noise of a sampled
// measurement unless it is exact.
func (l *lab) Compare(
	_ context.Context,
	_, dist string,
	opts analysis.CompareOptions,
) (*analysis.Comparison, error) {
	l.mu.Lock()
	p := l.params[dist]
	draw := l.rng.NormFloat64()
	l.mu.Unlock()

	bitrate, vmaf, err := l.grid.at(p.Height, p.CRF)
	if err != nil {
		return nil, err
	}

	halfWidth := 0.0
	if !opts.Quality.Exact {
		vmaf += l.bias + l.noise*draw
		halfWidth = 1.96 * l.noise
	}

	return &analysis.Comparison{
		Distorted: &analysis.Report{Bitstream: &bitstream.Report{AverageBitrate: int64(bitrate)}},
		VMAF:      &quality.Result{Mean: vmaf, HalfWidth: halfWidth},
	}, nil
}

// Encode records the settings the comparison of dst answers from.
func (l *lab) Encode(
	_ context.Context,
	_ encode.Codec,
	_, dst string,
	p encode.Params,
) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.params[dst] = p
	l.encodes++

	return nil
}

// EncodeChunks is not replayed.
func (l *lab) EncodeChunks(
	context.Context,
	encode.Codec,
	encode.ChunkSource,
	string,
	[]encode.Chunk,
	encode.Params,
) error {
	return ErrChunks
}

// Digest does nothing: the grid is the digest.
func (l *lab) Digest(
	context.Context,
	encode.DigestSpec,
) error {
	return nil
}
