package ssimulacra2

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestKernel checks the taps against the recursion they replace, run on an
// impulse.
func TestKernel(
	t *testing.T,
) {
	want := []float64{0.2646211054881985, 0.2129285920104222, 0.10933537277746032, 0.03601111465836447, 0.009414367809653842}

	sum := float64(kernel[0])
	for d, v := range kernel {
		assert.InDelta(t, want[d], v, 1e-7)

		if d > 0 {
			sum += 2 * float64(v)
		}
	}

	assert.InDelta(t, 1, sum, 1e-7, "constants are kept")
}

// TestFIR checks the vector loop of the platform against the portable one,
// around its width.
func TestFIR(
	t *testing.T,
) {
	rng := rand.New(rand.NewPCG(1, 2))

	for _, n := range []int{1, 15, 16, 17, 100, 1920} {
		var rows [taps][]float32
		for r := range rows {
			rows[r] = make([]float32, n)
			for x := range rows[r] {
				rows[r][x] = rng.Float32()
			}
		}

		want, got := make([]float32, n), make([]float32, n)
		firPortable(want, &rows)
		fir(got, &rows)

		for x := range want {
			assert.InDelta(t, want[x], got[x], 1e-6, "%d samples, at %d", n, x)
		}
	}
}

func TestCbrt(
	t *testing.T,
) {
	for v := float32(opsinBias); v < 2; v *= 1.0007 {
		assert.InEpsilon(t, math.Cbrt(float64(v)), cbrt(v), 4e-7)
	}
}
