package ssimulacra2

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eko/qc/frame"
	"github.com/eko/qc/media"
)

// picture draws gradients, edges, texture and saturated colours, the same
// on every run.
func picture(
	width, height int,
) *image.NRGBA {
	rng := rand.New(rand.NewPCG(7, 11))
	img := image.NewNRGBA(image.Rect(0, 0, width, height))

	for y := range height {
		for x := range width {
			r := 40 + 170*float64(x)/float64(width)
			g := 128 + 90*math.Sin(float64(x)/9)*math.Cos(float64(y)/13)
			b := 220 - 180*float64(y)/float64(height)

			if (x/24+y/24)%5 == 0 {
				r, g, b = 235, 30, 40
			}

			if x > width/2 && y > height/2 {
				n := 50 * (rng.Float64() - 0.5)
				r, g, b = r+n, g+n, b+n
			}

			img.SetNRGBA(x, y, color.NRGBA{R: clamp8(r), G: clamp8(g), B: clamp8(b), A: 255})
		}
	}

	return img
}

func clamp8(
	v float64,
) uint8 {
	return uint8(min(max(math.Round(v), 0), 255))
}

// distort returns img with every pixel changed by f, given the picture and
// the coordinates.
func distort(
	img *image.NRGBA,
	f func(x, y, c int) float64,
) *image.NRGBA {
	out := image.NewNRGBA(img.Rect)

	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			i := out.PixOffset(x, y)
			for c := range 3 {
				out.Pix[i+c] = clamp8(f(x, y, c))
			}

			out.Pix[i+3] = 255
		}
	}

	return out
}

// distortions are typical of codecs, from invisible to destroyed.
func distortions(
	img *image.NRGBA,
) map[string]*image.NRGBA {
	at := func(x, y, c int) float64 {
		x, y = min(max(x, 0), img.Rect.Dx()-1), min(max(y, 0), img.Rect.Dy()-1)

		return float64(img.Pix[img.PixOffset(x, y)+c])
	}

	rng := rand.New(rand.NewPCG(3, 5))

	return map[string]*image.NRGBA{
		"one code value": distort(img, func(x, y, c int) float64 { return at(x, y, c) + float64((x+y)%2) }),
		"noise":          distort(img, func(x, y, c int) float64 { return at(x, y, c) + 12*(rng.Float64()-0.5) }),
		"blur": distort(img, func(x, y, c int) float64 {
			return (at(x-1, y, c) + at(x+1, y, c) + at(x, y-1, c) + at(x, y+1, c) + 2*at(x, y, c)) / 6
		}),
		"blocks":    distort(img, func(x, y, c int) float64 { return at(x/8*8+4, y/8*8+4, c) }),
		"banding":   distort(img, func(x, y, c int) float64 { return math.Round(at(x, y, c)/16) * 16 }),
		"chroma":    distort(img, func(x, y, c int) float64 { return at(x, y, c) + float64(c-1)*10 }),
		"identical": img,
	}
}

// scoreRGB scores two sRGB pictures, without the Y′CbCr decoding.
func scoreRGB(
	ref, dist *image.NRGBA,
	workers int,
) float64 {
	w, h := ref.Rect.Dx(), ref.Rect.Dy()
	m := New(w, h, media.Color{}, 8, workers)

	for i := range w * h {
		for c := range 3 {
			m.levels[0].ref[c][i] = float32(linear(float64(ref.Pix[4*i+c]) / 255))
			m.levels[0].dist[c][i] = float32(linear(float64(dist.Pix[4*i+c]) / 255))
		}
	}

	return m.compare()
}

// TestScore checks the scores against those of the reference tool
// (ssimulacra2 of libjxl 0.13.0) on the same pictures saved as PNG. The tool
// approximates the sRGB curve and cube roots, which shows on nearly
// identical pictures only: a port in double precision gives 97.17 where it
// gives 96.90 and qc 97.15.
func TestScore(
	t *testing.T,
) {
	testCases := []struct {
		name string
		// large is the score at 320×200, small at 237×131: odd, and too
		// small for the six scales.
		large, small float64
		delta        float64
	}{
		{name: "identical", large: 100, small: 100},
		{name: "one code value", large: 96.895508, small: 96.963354, delta: 0.3},
		{name: "noise", large: 86.631596, small: 86.644330, delta: 0.03},
		{name: "banding", large: 73.587164, small: 75.336297, delta: 0.03},
		{name: "chroma", large: 70.870706, small: 71.873549, delta: 0.03},
		{name: "blur", large: 66.733973, small: 67.126188, delta: 0.03},
		{name: "blocks", large: -36.707620, small: -32.463716, delta: 0.03},
	}

	large, small := picture(320, 200), picture(237, 131)
	distortedLarge, distortedSmall := distortions(large), distortions(small)

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got := scoreRGB(large, distortedLarge[testCase.name], 1)

			assert.InDelta(t, testCase.large, got, testCase.delta)
			assert.InDelta(t, testCase.small, scoreRGB(small, distortedSmall[testCase.name], 1), testCase.delta)
			assert.Equal(t, got, scoreRGB(large, distortedLarge[testCase.name], 7), "whatever the workers") //nolint:testifylint // bit-exact on purpose
		})
	}
}

// TestDecoding checks the linear RGB of flat frames.
func TestDecoding(
	t *testing.T,
) {
	testCases := []struct {
		name       string
		color      media.Color
		depth      int
		y, cb, cr  int
		wantR      float64
		wantG      float64
		wantB      float64
		resolution [2]int
	}{
		{name: "white", depth: 8, y: 235, cb: 128, cr: 128, wantR: 1, wantG: 1, wantB: 1, resolution: [2]int{64, 720}},
		{name: "black", depth: 10, y: 64, cb: 512, cr: 512, resolution: [2]int{64, 720}},
		{name: "full range grey", color: media.Color{Range: "pc"}, depth: 8, y: 128, cb: 128, cr: 128,
			wantR: 0.2159, wantG: 0.2159, wantB: 0.2159, resolution: [2]int{64, 720}},
		{name: "red, BT.709", depth: 8, y: 63, cb: 102, cr: 240, wantR: 1, resolution: [2]int{64, 720}},
		{name: "red, BT.601 when small", depth: 8, y: 81, cb: 90, cr: 240, wantR: 1, resolution: [2]int{64, 64}},
		{name: "red, BT.2020 signalled", color: media.Color{Space: "bt2020nc"}, depth: 10, y: 294, cb: 387, cr: 960, wantR: 1, resolution: [2]int{64, 720}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			w, h := testCase.resolution[0], testCase.resolution[1]
			m := New(w, h, testCase.color, testCase.depth, 2)
			f := flat(w, h, testCase.depth, testCase.y, testCase.cb, testCase.cr)

			assert.InDelta(t, 100, m.Measure(f, f), 0)

			rgb := [3][]float32{make([]float32, w*h), make([]float32, w*h), make([]float32, w*h)}
			m.decoder.rows(f, rgb, w, 0, h)

			for _, i := range []int{0, w - 1, w*h - 1} {
				assert.InDelta(t, testCase.wantR, rgb[0][i], 0.01)
				assert.InDelta(t, testCase.wantG, rgb[1][i], 0.01)
				assert.InDelta(t, testCase.wantB, rgb[2][i], 0.01)
			}
		})
	}
}

// flat is a frame of one colour.
func flat(
	width, height, depth int,
	y, cb, cr int,
) *frame.Frame {
	pool := frame.NewPool(width, height, frame.PoolOptions{Chroma: true, HighBitDepth: depth > 8})
	f := pool.Get()

	for plane, v := range map[*frame.Plane]int{&f.Luma: y, &f.Cb: cb, &f.Cr: cr} {
		if depth == 8 {
			for i := range plane.Pix {
				plane.Pix[i] = uint8(v)
			}

			continue
		}

		samples := plane.Uint16()
		for i := range samples {
			samples[i] = uint16(v)
		}
	}

	return f
}

func TestTooSmall(
	t *testing.T,
) {
	m := New(4, 4, media.Color{}, 8, 1)

	assert.InDelta(t, 100, m.Measure(flat(4, 4, 8, 16, 128, 128), flat(4, 4, 8, 235, 128, 128)), 0, "nothing to compare")
	assert.Positive(t, Memory(1920, 1080))
}

func BenchmarkMeasure(
	b *testing.B,
) {
	m := New(1920, 1080, media.Color{}, 8, 1)
	pool := frame.NewPool(1920, 1080, frame.PoolOptions{Chroma: true})
	ref, dist := pool.Get(), pool.Get()

	for i := range ref.Luma.Pix {
		ref.Luma.Pix[i] = uint8(16 + i*7%219)
		dist.Luma.Pix[i] = uint8(16 + i*5%219)
	}

	for b.Loop() {
		m.Measure(ref, dist)
	}
}
