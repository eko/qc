package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eko/qc/ladder/predict"
)

// writeCorpus writes the grid of one title whose quality saturates.
func writeCorpus(
	t *testing.T,
) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "corpus.jsonl")
	file, err := os.Create(path)
	require.NoError(t, err)

	defer file.Close()

	encoder := json.NewEncoder(file)

	for _, h := range []int{1080, 720, 360} {
		scale := 6e6 * math.Pow(float64(h)/1080, 2)
		ceiling := 99 - 13*math.Log2(1080/float64(h))

		for crf := 13.0; crf <= 48; crf += 3.5 {
			bitrate := scale * math.Exp(-0.115*(crf-23))
			require.NoError(t, encoder.Encode(predict.Row{
				Kind: predict.GridKind, Source: "title.mov", Codec: "h264", Preset: "fast", Width: h * 16 / 9, Height: h, CRF: crf,
				SegmentSeconds: 2, Bits: []int64{int64(2 * bitrate)}, VMAF: []float64{ceiling * (1 - math.Exp(-bitrate/(0.4*scale)))},
			}))
		}
	}

	return path
}

func TestRun(
	t *testing.T,
) {
	corpus := writeCorpus(t)

	testCases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{name: "curves", args: []string{corpus}, want: "ladder.Curve"},
		{name: "no corpus", code: 2},
		{name: "unknown codec", args: []string{"-codec", "vp9", corpus}, code: 1},
		{name: "no title of the codec", args: []string{"-codec", "av1", corpus}, code: 1},
		{name: "missing file", args: []string{filepath.Join(t.TempDir(), "none.jsonl")}, code: 1},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			require.Equal(t, testCase.code, run(testCase.args, &stdout, &stderr), stderr.String())
			assert.Contains(t, stdout.String(), testCase.want)
		})
	}
}
