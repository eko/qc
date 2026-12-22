//go:build arm64 && !purego

package ssimulacra2

// firLanes is the number of samples of an iteration of firNEON.
const firLanes = 16

// firNEON is firPortable over n samples, a positive multiple of firLanes,
// with fused multiply-adds: it can differ from it in the last bit.
//
//go:noescape
func firNEON(dst *float32, rows *[taps]*float32, k *[reach + 1]float32, n int)

// fir blurs rows into dst, sixteen samples at a time.
func fir(
	dst []float32,
	rows *[taps][]float32,
) {
	n := len(dst) - len(dst)%firLanes

	if n > 0 {
		var pointers [taps]*float32
		for t, row := range rows {
			pointers[t] = &row[:len(dst)][0]
		}

		firNEON(&dst[0], &pointers, &kernel, n)
	}

	if n == len(dst) {
		return
	}

	var rest [taps][]float32
	for t, row := range rows {
		rest[t] = row[n:len(dst)]
	}

	firPortable(dst[n:], &rest)
}
