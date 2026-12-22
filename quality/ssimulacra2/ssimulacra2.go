// Package ssimulacra2 is a pure-Go implementation of SSIMULACRA 2.1, the
// perceptual metric of Cloudinary (BSD licence,
// https://github.com/cloudinary/ssimulacra2): structure, ringing and blur
// errors in the XYB colour space over six scales, weighted to match human
// opinions of compressed pictures. It shares nothing with VMAF, neither
// features nor training data, which is what makes it a second opinion.
//
// It is defined on SDR pictures only: 100 is identical, 90 visually
// lossless, 70 high, 50 medium and 30 low quality, and very distorted
// pictures go below 0. A video is measured frame by frame: nothing temporal
// is modelled.
package ssimulacra2

import (
	"math"
	"sync"

	"github.com/eko/qc/frame"
	"github.com/eko/qc/media"
)

const (
	// scales is the number of resolutions compared, each half the previous.
	scales = 6
	// minSize is the smallest side still halved.
	minSize = 8
	// c2 stabilises the structure term of SSIM.
	c2 = 0.0009
	// terms are the errors of a channel at a scale: structure, ringing and
	// blur, each as a 1-norm and a 4-norm.
	terms = 6
)

// Meter measures frame pairs. It is stateless between frames but keeps
// scratch space: one Meter per goroutine.
type Meter struct {
	workers int
	decoder *decoder
	// levels are the scales, the pictures' own size first.
	levels []level
	bands  []*band
}

// level holds a pair of pictures at one scale: linear RGB until the next
// scale is made from it, XYB from then on.
type level struct {
	width, height int
	ref, dist     [3][]float32
	// rows are the summed errors of every row, combined in row order so
	// that the score does not depend on the number of workers.
	rows []rowErrors
}

// rowErrors are the sums of the errors of a row, then of their 4th powers.
type rowErrors struct {
	structure, ringing, blur    float64
	structure4, ringing4, blur4 float64
}

// New returns a Meter of width×height 4:2:0 frames (even dimensions) of
// bitDepth bits, SDR, in the given colour description. workers bounds the
// goroutines sharing the rows of one frame.
func New(
	width, height int,
	color media.Color,
	bitDepth int,
	workers int,
) *Meter {
	m := &Meter{workers: max(1, workers), decoder: newDecoder(color, height, bitDepth)}

	// Like the reference, which looks at the size before halving it: the
	// last scale may be under minSize.
	for w, h, previous := width, height, min(width, height); len(m.levels) < scales && previous >= minSize; w, h = (w+1)/2, (h+1)/2 {
		previous = min(w, h)
		l := level{width: w, height: h, rows: make([]rowErrors, h)}
		for c := range 3 {
			l.ref[c], l.dist[c] = make([]float32, w*h), make([]float32, w*h)
		}

		m.levels = append(m.levels, l)
	}

	for range m.workers {
		m.bands = append(m.bands, newBand(width))
	}

	return m
}

// Memory is the size of the pictures a Meter of width×height keeps.
func Memory(
	width, height int,
) int64 {
	const (
		planes = 6
		bytes  = 4
	)

	// The smaller scales add a third.
	return int64(width) * int64(height) * planes * bytes * 4 / 3
}

// Measure returns the SSIMULACRA 2.1 score of dist against ref, 100 or
// less. Both frames must be width×height with chroma, at the Meter's bit
// depth.
func (m *Meter) Measure(
	ref, dist *frame.Frame,
) float64 {
	if len(m.levels) == 0 {
		return score(nil)
	}

	first := &m.levels[0]

	m.parallel(first.height, func(_ *band, from, to int) {
		m.decoder.rows(ref, first.ref, first.width, from, to)
		m.decoder.rows(dist, first.dist, first.width, from, to)
	})

	return m.compare()
}

// compare scores the linear RGB pictures of the first level.
func (m *Meter) compare() float64 {
	errors := make([][3][terms]float64, len(m.levels))

	for i := range m.levels {
		l := &m.levels[i]

		if i+1 < len(m.levels) {
			next := &m.levels[i+1]

			m.parallel(next.height, func(_ *band, from, to int) {
				for c := range 3 {
					halve(next.ref[c], l.ref[c], next.width, l.width, l.height, from, to)
					halve(next.dist[c], l.dist[c], next.width, l.width, l.height, from, to)
				}
			})
		}

		m.parallel(l.height, func(_ *band, from, to int) {
			toXYB(&l.ref, from*l.width, to*l.width)
			toXYB(&l.dist, from*l.width, to*l.width)
		})

		for c := range 3 {
			m.parallel(l.height, func(b *band, from, to int) {
				b.measure(l, c, from, to)
			})

			errors[i][c] = l.norms()
		}
	}

	return score(errors)
}

// parallel splits rows into one band per worker, on the calling goroutine
// when there is a single one.
func (m *Meter) parallel(
	rows int,
	measure func(b *band, from, to int),
) {
	per := (rows + m.workers - 1) / m.workers
	if per >= rows {
		measure(m.bands[0], 0, rows)

		return
	}

	var wg sync.WaitGroup

	for i, b := range m.bands {
		from, to := i*per, min((i+1)*per, rows)
		if from >= to {
			break
		}

		wg.Go(func() { measure(b, from, to) })
	}

	wg.Wait()
}

// norms combines the rows of a channel into its errors, in the order the
// weights apply: structure, ringing and blur, as 1-norms then as 4-norms.
func (l *level) norms() [terms]float64 {
	var sum rowErrors

	for _, r := range l.rows {
		sum.structure += r.structure
		sum.ringing += r.ringing
		sum.blur += r.blur
		sum.structure4 += r.structure4
		sum.ringing4 += r.ringing4
		sum.blur4 += r.blur4
	}

	n := float64(l.width * l.height)
	norm4 := func(v float64) float64 { return math.Sqrt(math.Sqrt(v / n)) }

	return [terms]float64{
		sum.structure / n, sum.ringing / n, sum.blur / n,
		norm4(sum.structure4), norm4(sum.ringing4), norm4(sum.blur4),
	}
}

// score weighs the errors of every scale and channel into the score. The
// weights are consumed in order, so that a picture too small for the six
// scales reads them as the reference implementation does.
func score(
	errors [][3][terms]float64,
) float64 {
	sum, i := 0.0, 0

	for c := range 3 {
		for _, scale := range errors {
			for _, e := range scale[c] {
				sum += weights[i] * e
				i++
			}
		}
	}

	sum *= 0.9562382616834844
	sum = 2.326765642916932*sum - 0.020884521182843837*sum*sum + 6.248496625763138e-05*sum*sum*sum

	if sum <= 0 {
		return 100
	}

	return 100 - 10*math.Pow(sum, 0.6276336467831387)
}

// weights of the errors, by channel (X, Y, B), scale, norm and error, from
// the reference implementation.
var weights = [3 * scales * terms]float64{
	0, 0.0007376606707406586, 0, 0, 0.0007793481682867309, 0,
	0, 0.0004371155730107379, 0, 1.1041726426657346, 0.00066284834129271, 0.00015231632783718752,
	0, 0.0016406437456599754, 0, 1.8422455520539298, 11.441172603757666, 0,
	0.0007989109436015163, 0.000176816438078653, 0, 1.8787594979546387, 10.94906990605142, 0,
	0.0007289346991508072, 0.9677937080626833, 0, 0.00014003424285435884, 0.9981766977854967, 0.00031949755934435053,
	0.0004550992113792063, 0, 0, 0.0013648766163243398, 0, 0,

	0, 0, 0, 7.466890328078848, 0, 17.445833984131262,
	0.0006235601634041466, 0, 0, 6.683678146179332, 0.00037724407979611296, 1.027889937768264,
	225.20515300849274, 0, 0, 19.213238186143016, 0.0011401524586618361, 0.001237755635509985,
	176.39317598450694, 0, 0, 24.43300999870476, 0.28520802612117757, 0.0004485436923833408,
	0, 0, 0, 34.77906344483772, 44.835625328877896, 0,
	0, 0, 0, 0, 0, 0,

	0, 0.0008680556573291698, 0, 0, 0, 0,
	0, 0.0005313191874358747, 0, 0.00016533814161379112, 0, 0,
	0, 0, 0, 0.0004179171803251336, 0.0017290828234722833, 0,
	0.0020827005846636437, 0, 0, 8.826982764996862, 23.19243343998926, 0,
	95.1080498811086, 0.9863978034400682, 0.9834382792465353, 0.0012286405048278493, 171.2667255897307, 0.9807858872435379,
	0, 0, 0, 0.0005130064588990679, 0, 0.00010854057858411537,
}
