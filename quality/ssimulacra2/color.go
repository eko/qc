package ssimulacra2

import (
	"math"

	"github.com/eko/qc/frame"
	"github.com/eko/qc/media"
)

// lightSteps quantises non-linear R′G′B′ (0–1) for the light table: 64
// times finer than 8-bit code values.
const lightSteps = 1 << 14

// sdHeight is the tallest picture assumed BT.601 without signalling.
const sdHeight = 576

// decoder turns Y′CbCr code values into linear RGB through tables built
// once; it is read-only afterwards.
type decoder struct {
	luma, chroma []float32
	light        []float32
	// Coefficients of the inverse matrix.
	crR, cbB, crG, cbG float32
}

// newDecoder builds the tables of an SDR signal. R′G′B′ is read with the
// sRGB curve, as an image viewer shows a frame exported by ffmpeg: what the
// metric was tuned on, and what its reference tool measures. BT.2020
// primaries are not converted.
func newDecoder(
	color media.Color,
	height int,
	bitDepth int,
) *decoder {
	kr, kb := lumaCoefficients(color.Space, height)
	kg := 1 - kr - kb
	codes := 1 << bitDepth
	unit := float64(int(1) << (bitDepth - 8))

	d := &decoder{
		luma: make([]float32, codes), chroma: make([]float32, codes), light: make([]float32, lightSteps+1),
		crR: float32(2 - 2*kr), cbB: float32(2 - 2*kb),
		crG: float32(-kr * (2 - 2*kr) / kg), cbG: float32(-kb * (2 - 2*kb) / kg),
	}

	yOff, yScale, cScale := 16*unit, 219*unit, 224*unit
	if color.FullRange() {
		yOff, yScale, cScale = 0, float64(codes-1), float64(codes-1)
	}

	for v := range codes {
		d.luma[v] = float32((float64(v) - yOff) / yScale)
		d.chroma[v] = float32((float64(v) - 128*unit) / cScale)
	}

	for i := range d.light {
		d.light[i] = float32(linear(float64(i) / lightSteps))
	}

	return d
}

// lumaCoefficients are KR and KB of a matrix named like ffmpeg's; an
// unsignalled one is BT.601 for standard definition, BT.709 above.
func lumaCoefficients(
	space string,
	height int,
) (kr, kb float64) {
	switch space {
	case "bt2020nc", "bt2020c":
		return 0.2627, 0.0593
	case "bt470bg", "smpte170m":
		return 0.299, 0.114
	case "bt709":
		return 0.2126, 0.0722
	}

	if height <= sdHeight {
		return 0.299, 0.114
	}

	return 0.2126, 0.0722
}

// linear is the sRGB EOTF.
func linear(
	v float64,
) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}

	return math.Pow((v+0.055)/1.055, 2.4)
}

// rows decodes rows from to to (excluded) of f into linear RGB planes.
func (d *decoder) rows(
	f *frame.Frame,
	rgb [3][]float32,
	width int,
	from, to int,
) {
	if f.Luma.BytesPerSample == 2 {
		decodeRows(d, [3][]uint16{f.Luma.Uint16(), f.Cb.Uint16(), f.Cr.Uint16()},
			[2]int{f.Luma.Stride / 2, f.Cb.Stride / 2}, f.Cb.Height, rgb, width, from, to)

		return
	}

	decodeRows(d, [3][]uint8{f.Luma.Pix, f.Cb.Pix, f.Cr.Pix},
		[2]int{f.Luma.Stride, f.Cb.Stride}, f.Cb.Height, rgb, width, from, to)
}

// decodeRows interpolates the 4:2:0 chroma linearly, sited as H.264, HEVC
// and AV1 video is by default: on even columns, between two rows.
func decodeRows[T uint8 | uint16](
	d *decoder,
	planes [3][]T,
	strides [2]int,
	chromaHeight int,
	rgb [3][]float32,
	width int,
	from, to int,
) {
	last := width/2 - 1
	mask := len(d.luma) - 1

	for y := from; y < to; y++ {
		luma := planes[0][y*strides[0]:][:width]
		r, g, b := rgb[0][y*width:][:width], rgb[1][y*width:][:width], rgb[2][y*width:][:width]

		// The nearest chroma row weighs 3/4, the next one on the other
		// side 1/4.
		near := y / 2
		far := min(max(near+2*(y&1)-1, 0), chromaHeight-1)
		cb0, cb1 := planes[1][near*strides[1]:], planes[1][far*strides[1]:]
		cr0, cr1 := planes[2][near*strides[1]:], planes[2][far*strides[1]:]

		at := func(x int) (cb, cr float32) {
			return 0.75*d.chroma[int(cb0[x])&mask] + 0.25*d.chroma[int(cb1[x])&mask],
				0.75*d.chroma[int(cr0[x])&mask] + 0.25*d.chroma[int(cr1[x])&mask]
		}

		cb, cr := at(0)

		for x := 0; x < width; x += 2 {
			nextCb, nextCr := at(min(x/2+1, last))

			d.pixel(r, g, b, x, d.luma[int(luma[x])&mask], cb, cr)
			d.pixel(r, g, b, x+1, d.luma[int(luma[x+1])&mask], (cb+nextCb)/2, (cr+nextCr)/2)

			cb, cr = nextCb, nextCr
		}
	}
}

// pixel writes the linear RGB of a pixel.
func (d *decoder) pixel(
	r, g, b []float32,
	x int,
	luma, cb, cr float32,
) {
	r[x] = d.light[quantise(luma+d.crR*cr)]
	g[x] = d.light[quantise(luma+d.crG*cr+d.cbG*cb)]
	b[x] = d.light[quantise(luma+d.cbB*cb)]
}

func quantise(
	v float32,
) int {
	return int(min(max(v, 0), 1)*lightSteps + 0.5)
}

// halve averages 2×2 blocks of src into rows from to to of dst, repeating
// the last column and row of odd sizes.
func halve(
	dst, src []float32,
	width, srcWidth, srcHeight int,
	from, to int,
) {
	for y := from; y < to; y++ {
		out := dst[y*width:][:width]
		a := src[2*y*srcWidth:][:srcWidth]
		b := src[min(2*y+1, srcHeight-1)*srcWidth:][:srcWidth]

		for x := range srcWidth / 2 {
			out[x] = (a[2*x] + a[2*x+1] + b[2*x] + b[2*x+1]) / 4
		}

		if srcWidth%2 == 1 {
			out[width-1] = (a[srcWidth-1] + b[srcWidth-1]) / 2
		}
	}
}

// Opsin absorbance of libjxl: linear RGB to the responses of the L, M and S
// cones.
const (
	mL0, mL1, mL2 = 0.30, 1 - 0.30 - 0.078, 0.078
	mM0, mM1, mM2 = 0.23, 1 - 0.23 - 0.078, 0.078
	mS0, mS1, mS2 = 0.24342268924547819, 0.20476744424496821, 1 - 0.24342268924547819 - 0.20476744424496821
	opsinBias     = 0.0037930732552754493
)

// opsinShift is the cube root of opsinBias: black is 0.
var opsinShift = float32(math.Cbrt(opsinBias))

// toXYB converts pixels from to to (excluded) from linear RGB to XYB in
// place, scaled to about 0–1 as the reference does.
func toXYB(
	planes *[3][]float32,
	from, to int,
) {
	r, g, b := planes[0][from:to], planes[1][from:to], planes[2][from:to]
	g, b = g[:len(r)], b[:len(r)]

	for i := range r {
		vr, vg, vb := r[i], g[i], b[i]
		l := cbrt(mL0*vr+mL1*vg+mL2*vb+opsinBias) - opsinShift
		m := cbrt(mM0*vr+mM1*vg+mM2*vb+opsinBias) - opsinShift
		s := cbrt(mS0*vr+mS1*vg+mS2*vb+opsinBias) - opsinShift

		y := (l + m) / 2
		r[i] = (l-m)/2*14 + 0.42
		g[i] = y + 0.01
		b[i] = s - y + 0.55
	}
}

// cbrt is the cube root of a positive number: an estimate from its
// exponent, then two steps of Halley's method, which triple its correct
// digits each. Within 2·10⁻⁷ of math.Cbrt, several times faster.
func cbrt(
	v float32,
) float32 {
	t := math.Float32frombits(math.Float32bits(v)/3 + 0x2a514067)

	for range 2 {
		cube := t * t * t
		t *= (cube + 2*v) / (2*cube + v)
	}

	return t
}
