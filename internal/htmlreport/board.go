package htmlreport

import (
	"fmt"
	"strings"

	"github.com/eko/qc/ladder"
)

// board shows a ladder as what it delivers: the screen of every rung drawn
// to scale, next to its bitrate and quality.
type board struct {
	Width, Height int
	Screens       []screen
	Rungs         []boardRung
}

// screen is a resolution of the ladder, drawn to scale from the bottom
// left corner of the board.
type screen struct {
	X, Y, Width, Height float64
	Label               string
	// Rungs are the numbers of the rungs at this resolution.
	Rungs string
}

// TextX and TextY place the label in the top right corner, where no
// smaller screen reaches.
func (s screen) TextX() float64 {
	return s.X + s.Width - screenLabelInset
}

// TextY is the baseline of the label.
func (s screen) TextY() float64 {
	return s.Y + screenLabelDrop
}

// boardRung is a rung as the board lists it.
type boardRung struct {
	Number     int
	Screen     string
	Resolution string
	Bitrate    string
	// Fill is the bitrate in percent of the highest of the ladder.
	Fill    float64
	VMAF    string
	Checked bool
	CRF     string
	PerHour string
}

const (
	// boardWidth is the width of the drawing of the screens.
	boardWidth = 480
	// screenInset keeps the outlines inside the drawing.
	screenInset = 1.5
	// screenLabelInset and screenLabelDrop place the label of a screen.
	screenLabelInset = 7
	screenLabelDrop  = 17
)

// newBoard draws the rungs of a ladder, nil without any.
func newBoard(
	rungs []ladder.Rung,
) *board {
	widest, highest, rate := 0, 0, int64(0)
	for _, r := range rungs {
		widest, highest, rate = max(widest, r.Width), max(highest, r.Height), max(rate, rungBitrate(r))
	}

	if widest == 0 || highest == 0 || rate == 0 {
		return nil
	}

	// A portrait ladder is as tall as a landscape one is wide.
	scale := float64(boardWidth-2*screenInset) / float64(max(widest, highest))
	b := &board{
		Width:  int(float64(widest)*scale + 2*screenInset),
		Height: int(float64(highest)*scale + 2*screenInset),
	}

	drawn := map[[2]int]int{}

	for i, r := range rungs {
		b.Rungs = append(b.Rungs, newBoardRung(i, r, rate))

		at, ok := drawn[[2]int{r.Width, r.Height}]
		if !ok {
			w, h := float64(r.Width)*scale, float64(r.Height)*scale
			at = len(b.Screens)
			drawn[[2]int{r.Width, r.Height}] = at
			b.Screens = append(b.Screens, screen{X: screenInset, Y: float64(b.Height) - screenInset - h, Width: w, Height: h, Label: b.Rungs[i].Screen})
		}

		b.Screens[at].Rungs = strings.TrimSpace(fmt.Sprintf("%s %d", b.Screens[at].Rungs, i+1))
	}

	return b
}

// newBoardRung is rung i as the board lists it: as verified when it was.
func newBoardRung(
	i int,
	r ladder.Rung,
	highest int64,
) boardRung {
	rate, score := rungBitrate(r), rungVMAF(r)

	return boardRung{
		Number: i + 1, Screen: fmt.Sprintf("%dp", min(r.Width, r.Height)), Resolution: fmt.Sprintf("%d×%d", r.Width, r.Height),
		Bitrate: bitrateLabel(float64(rate)), Fill: float64(rate) / float64(highest) * 100,
		VMAF: fmt.Sprintf("%.1f", score), Checked: r.Measured != nil,
		CRF: fmt.Sprintf("%.1f", r.CRF), PerHour: sizeLabel(float64(rate) * secondsPerHour / bitsPerByte),
	}
}

// bitsPerByte converts bitrates to sizes.
const bitsPerByte = 8

// sizeLabel writes a size in decimal units, as storage and delivery are
// billed.
func sizeLabel(
	bytes float64,
) string {
	switch {
	case bytes >= 1e12:
		return fmt.Sprintf("%.2f TB", bytes/1e12)
	case bytes >= 1e9:
		return fmt.Sprintf("%.2f GB", bytes/1e9)
	case bytes >= 1e6:
		return fmt.Sprintf("%.0f MB", bytes/1e6)
	}

	return fmt.Sprintf("%.0f kB", bytes/1e3)
}
