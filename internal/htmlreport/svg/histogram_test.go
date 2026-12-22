package svg

import (
	"math"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHistogram(
	t *testing.T,
) {
	columns := regexp.MustCompile(`class="column"`)

	testCases := []struct {
		name   string
		values []float64
		want   int
	}{
		{name: "nothing to count"},
		{name: "one value", values: []float64{5}, want: 1},
		{name: "empty classes draw nothing", values: []float64{0, 0, 10}, want: 2},
		{name: "unusable values are left out", values: []float64{1, math.NaN(), math.Inf(1)}, want: 1},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			html := string(Histogram{
				Title: "<x>", Width: 400, Values: testCase.values, Classes: 5,
				Format: func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) },
			}.HTML())

			assert.Len(t, columns.FindAllString(html, -1), testCase.want)
			assert.NotContains(t, html, "NaN")
			assert.NotContains(t, html, "Inf")
			assert.NotContains(t, html, "<x>", "titles are escaped")
		})
	}
}
