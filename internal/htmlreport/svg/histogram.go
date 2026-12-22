package svg

import (
	"fmt"
	"html/template"
	"math"
	"strings"
)

// Geometry of a histogram, in SVG units.
const (
	histHeight = 210
	histLeft   = 44
	histRight  = 12
	histTop    = 22
	histBottom = 26
	histGap    = 2
	histTicks  = 4
	histLabels = 8
)

// Histogram shows how values spread: the share of them in each class.
type Histogram struct {
	Title string
	Width int
	// Values are the measured values; non-finite ones are left out.
	Values []float64
	// Step is the width of a class; zero picks one giving about Classes
	// of them.
	Step    float64
	Classes int
	Color   string
	// Format writes a value of the axis.
	Format func(float64) string
	Marks  []Mark
}

// histClass is a class of a histogram: its lower bound and the share of
// the values it holds.
type histClass struct {
	from, share float64
	count       int
}

// classes sorts the values into classes of one width.
func (c Histogram) classes() ([]histClass, float64) {
	lo, hi, n := math.Inf(1), math.Inf(-1), 0

	for _, v := range c.Values {
		if isFinite(v) {
			lo, hi, n = min(lo, v), max(hi, v), n+1
		}
	}

	if n == 0 {
		return nil, 0
	}

	step := c.Step
	if step <= 0 {
		step = niceStep(max(hi-lo, minLogX), max(c.Classes, 1))
	}

	first := math.Floor(lo / step)
	out := make([]histClass, int(math.Floor(hi/step)-first)+1)

	for _, v := range c.Values {
		if isFinite(v) {
			i := min(max(int(math.Floor(v/step)-first), 0), len(out)-1)
			out[i].count++
		}
	}

	for i := range out {
		out[i].from = (first + float64(i)) * step
		out[i].share = float64(out[i].count) / float64(n)
	}

	return out, step
}

// HTML renders the histogram as a figure, empty without a finite value.
func (c Histogram) HTML() template.HTML {
	classes, step := c.classes()
	if len(classes) == 0 {
		return ""
	}

	highest := 0.0
	for _, cl := range classes {
		highest = max(highest, cl.share)
	}

	yStep := niceStep(highest, histTicks)
	highest = math.Ceil(highest/yStep-1e-9) * yStep

	left, right := float64(histLeft), float64(c.Width-histRight)
	top, bottom := float64(histTop), float64(histHeight-histBottom)
	lo := classes[0].from
	hi := lo + float64(len(classes))*step
	x := func(v float64) float64 { return left + (v-lo)/(hi-lo)*(right-left) }
	y := func(v float64) float64 { return bottom - v/highest*(bottom-top) }

	var b strings.Builder

	figureHead(&b, c.Title)
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" class="chart-svg" role="img" aria-label="%s">`, c.Width, histHeight, template.HTMLEscapeString(c.Title))

	for v := 0.0; v <= highest+yStep/2; v += yStep {
		fmt.Fprintf(&b, `<line class="grid" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, left, right, y(v), y(v))
		fmt.Fprintf(&b, `<text class="axis" x="%.1f" y="%.1f" text-anchor="end">%.0f%%</text>`, left-8, y(v)+4, v*100)
	}

	every := max(1, int(math.Ceil(float64(len(classes))/histLabels)))

	for i, cl := range classes {
		if i%every == 0 {
			fmt.Fprintf(&b, `<text class="axis" x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, x(cl.from), bottom+16, template.HTMLEscapeString(c.Format(cl.from)))
		}

		if cl.count == 0 {
			continue
		}

		width := max(x(cl.from+step)-x(cl.from)-histGap, 1)
		fmt.Fprintf(&b, `<g class="column"><title>%s to %s: %.1f%% (%d)</title><rect class="hit" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/><path fill="%s" d="%s"/></g>`,
			template.HTMLEscapeString(c.Format(cl.from)), template.HTMLEscapeString(c.Format(cl.from+step)), cl.share*100, cl.count,
			x(cl.from), top, width, bottom-top, c.Color, columnPath(x(cl.from)+histGap/2, y(cl.share), width, bottom-y(cl.share)))
	}

	c.drawMarks(&b, lo, hi, x)
	fmt.Fprintf(&b, `<line class="baseline" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, left, right, bottom, bottom)
	b.WriteString(`</svg></figure>`)

	return template.HTML(b.String()) //nolint:gosec // built from numbers and escaped labels
}

// drawMarks draws the labelled values between lo and hi, placed by x.
func (c Histogram) drawMarks(
	b *strings.Builder,
	lo, hi float64,
	x func(float64) float64,
) {
	for _, m := range c.Marks {
		if m.Value < lo || m.Value > hi {
			continue
		}

		anchor := "middle"

		switch at := x(m.Value); {
		case at > float64(c.Width-histRight)-edgeLabel:
			anchor = "end"
		case at < histLeft+edgeLabel:
			anchor = "start"
		}

		fmt.Fprintf(b, `<line class="line guide" stroke="currentColor" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, x(m.Value), x(m.Value), float64(histTop-4), float64(histHeight-histBottom))
		fmt.Fprintf(b, `<text class="guide-label" fill="currentColor" x="%.1f" y="%.1f" text-anchor="%s">%s</text>`, x(m.Value), float64(histTop-9), anchor, template.HTMLEscapeString(m.Label))
	}
}

// columnPath is a column standing on its baseline, its top rounded.
func columnPath(
	x, y, width, height float64,
) string {
	r := min(barRadius, width/2, height)

	return fmt.Sprintf("M%.1f %.1fv%.1fa%.1f %.1f 0 0 1 %.1f %.1fh%.1fa%.1f %.1f 0 0 1 %.1f %.1fv%.1fz",
		x, y+height, r-height, r, r, r, -r, width-2*r, r, r, r, r, height-r)
}
