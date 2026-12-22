package ssimulacra2

import "math"

const (
	// reach is how far the blur sees on each side. The reference blurs with
	// a recursive Gaussian of σ = 1.5, a sum of cosines truncated at 5
	// samples where they are all zero: nine taps.
	reach = 4
	taps  = 2*reach + 1
	// signals are the blurred quantities of a channel: both pictures, their
	// squares and their product.
	signals = 5
)

// kernel is the impulse response of the reference's recursive Gaussian,
// from its centre outwards.
var kernel = gaussian()

// gaussian computes the taps of libjxl's recursive Gaussian of σ = 1.5
// (Charalampidis, "Recursive Implementation of the Gaussian Filter Using
// Truncated Cosine Functions", 2016): Σ β_k·cos(ω_k·d) for three
// frequencies, whose β make the filter keep constants and match the
// Gaussian's variance. As taps it needs no recursion, vectorises and
// accumulates no rounding error.
func gaussian() [reach + 1]float32 {
	const (
		sigma  = 1.5
		radius = 5.0
	)

	var omega, p, r, rho [3]float64

	for k, sign := range []float64{1, -1, 1} {
		omega[k] = float64(2*k+1) * math.Pi / (2 * radius)
		p[k] = sign / math.Tan(omega[k]/2)
		r[k] = sign * p[k] * p[k] / math.Sin(omega[k])
		rho[k] = math.Exp(-sigma*sigma*omega[k]*omega[k]/2) / radius
	}

	d13 := p[0]*r[1] - r[0]*p[1]
	z15 := (p[1]*r[2] - r[1]*p[2]) / d13
	z35 := (p[2]*r[0] - r[2]*p[0]) / d13

	beta := solve([3][4]float64{
		{p[0], p[1], p[2], 1},
		{r[0], r[1], r[2], radius*radius - sigma*sigma},
		{z15, z35, 1, z15*rho[0] + z35*rho[1] + rho[2]},
	})

	var out [reach + 1]float32

	for d := range out {
		v := 0.0
		for k, b := range beta {
			v += b * math.Cos(omega[k]*float64(d))
		}

		out[d] = float32(v)
	}

	return out
}

// solve solves three equations, right-hand sides last (Cramer's rule).
func solve(
	m [3][4]float64,
) [3]float64 {
	det := func(a, b, c int) float64 {
		return m[0][a]*(m[1][b]*m[2][c]-m[1][c]*m[2][b]) -
			m[0][b]*(m[1][a]*m[2][c]-m[1][c]*m[2][a]) +
			m[0][c]*(m[1][a]*m[2][b]-m[1][b]*m[2][a])
	}

	d := det(0, 1, 2)

	return [3]float64{det(3, 1, 2) / d, det(0, 3, 2) / d, det(0, 1, 3) / d}
}

// band is the scratch space of a worker: the last rows blurred
// horizontally, enough to blur the next one vertically without keeping
// whole pictures.
type band struct {
	// padded is a row with zeros on both sides: the blur sees zeros
	// outside of the picture, like the reference.
	padded []float32
	zero   []float32
	ring   [signals][taps][]float32
	out    [signals][]float32
}

func newBand(
	width int,
) *band {
	b := &band{padded: make([]float32, width+2*reach), zero: make([]float32, width)}

	for s := range signals {
		b.out[s] = make([]float32, width)
		for t := range taps {
			b.ring[s][t] = make([]float32, width)
		}
	}

	return b
}

// measure sums the errors of rows from to to (excluded) of channel c.
func (b *band) measure(
	l *level,
	c int,
	from, to int,
) {
	w := l.width

	for y := max(from-reach, 0); y < min(from+reach, l.height); y++ {
		b.horizontal(l, c, y)
	}

	for y := from; y < to; y++ {
		if y+reach < l.height {
			b.horizontal(l, c, y+reach)
		}

		for s := range signals {
			var rows [taps][]float32

			for t := range taps {
				rows[t] = b.zero[:w]
				if at := y + t - reach; at >= 0 && at < l.height {
					rows[t] = b.ring[s][at%taps][:w]
				}
			}

			fir(b.out[s][:w], &rows)
		}

		l.rows[y] = b.errors(l.ref[c][y*w:(y+1)*w], l.dist[c][y*w:(y+1)*w])
	}
}

// horizontal blurs the signals of row y along it, into the ring.
func (b *band) horizontal(
	l *level,
	c, y int,
) {
	w := l.width
	ref, dist := l.ref[c][y*w:(y+1)*w], l.dist[c][y*w:(y+1)*w]
	in := b.padded[reach : reach+w]
	clear(b.padded[reach+w : 2*reach+w])

	var rows [taps][]float32
	for t := range taps {
		rows[t] = b.padded[t : t+w]
	}

	for s := range signals {
		switch s {
		case 0:
			copy(in, ref)
		case 1:
			copy(in, dist)
		case 2:
			multiply(in, ref, ref)
		case 3:
			multiply(in, dist, dist)
		case 4:
			multiply(in, ref, dist)
		}

		fir(b.ring[s][y%taps][:w], &rows)
	}
}

func multiply(
	dst, a, b []float32,
) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := range dst {
		dst[i] = a[i] * b[i]
	}
}

// firPortable writes the nine-tap symmetric blur of rows into dst.
func firPortable(
	dst []float32,
	rows *[taps][]float32,
) {
	n := len(dst)
	a, b, c, d, e := rows[0][:n], rows[1][:n], rows[2][:n], rows[3][:n], rows[4][:n]
	f, g, h, i := rows[5][:n], rows[6][:n], rows[7][:n], rows[8][:n]

	for x := range dst {
		dst[x] = kernel[0]*e[x] + kernel[1]*(d[x]+f[x]) + kernel[2]*(c[x]+g[x]) +
			kernel[3]*(b[x]+h[x]) + kernel[4]*(a[x]+i[x])
	}
}

// errors compares a row of the pictures around their blurred signals:
// structure is 1 − SSIM (without the luminance denominator of the original,
// as in the reference), ringing where the distorted picture has more detail
// than the reference, blur where it has less.
func (b *band) errors(
	ref, dist []float32,
) rowErrors {
	var sum rowErrors

	n := len(ref)
	dist = dist[:n]
	mu1, mu2, s11, s22, s12 := b.out[0][:n], b.out[1][:n], b.out[2][:n], b.out[3][:n], b.out[4][:n]

	for x, v := range ref {
		m1, m2 := mu1[x], mu2[x]
		diff := m1 - m2
		num := 2*(s12[x]-m1*m2) + c2
		den := (s11[x] - m1*m1) + (s22[x] - m2*m2) + c2

		structure := float64(max(1-(1-diff*diff)*num/den, 0))
		sum.structure += structure
		sum.structure4 += structure * structure * structure * structure

		detail := float64((1+abs(dist[x]-m2))/(1+abs(v-m1)) - 1)
		power := detail * detail * detail * detail

		if detail > 0 {
			sum.ringing += detail
			sum.ringing4 += power
		} else {
			sum.blur -= detail
			sum.blur4 += power
		}
	}

	return sum
}

func abs(
	v float32,
) float32 {
	return max(v, -v)
}
