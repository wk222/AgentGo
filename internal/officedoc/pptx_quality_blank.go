package officedoc

import (
	"fmt"
	"image"
)

const (
	gridCols = 24
	gridRows = 14
	// A grid cell has ink when at least inkShare of its sampled pixels differ from the page colour by more than inkDelta.
	inkShare = 0.03
	inkDelta = 24
	// minInkCells and maxInkCells bound the share of the page that has something on it.
	minInkCells = 0.25
	maxInkCells = 0.80
	// maxBlankRect is the largest share of the page one empty rectangle may take.
	maxBlankRect = 0.40
)

// inkGrid divides a rendered slide into gridCols x gridRows cells and says which of them have anything on them. The
// page colour is the most common colour of the image.
func inkGrid(img image.Image) (cells [gridRows][gridCols]bool, ok bool) {
	b := img.Bounds()
	if b.Dx() < gridCols*4 || b.Dy() < gridRows*4 {
		return cells, false
	}
	type rgb [3]uint8
	at := func(x, y int) rgb {
		r, g, bl, _ := img.At(x, y).RGBA()
		return rgb{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)}
	}
	votes := map[rgb]int{}
	const step = 3
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			c := at(x, y)
			votes[rgb{c[0] &^ 7, c[1] &^ 7, c[2] &^ 7}]++
		}
	}
	var page rgb
	best := -1
	for c, n := range votes {
		if n > best {
			page, best = c, n
		}
	}
	far := func(c rgb) bool {
		for i := range c {
			d := int(c[i]) - int(page[i]) - 4 // the page colour is the centre of its 8-wide bucket
			if d < 0 {
				d = -d
			}
			if d > inkDelta {
				return true
			}
		}
		return false
	}
	for row := 0; row < gridRows; row++ {
		for col := 0; col < gridCols; col++ {
			x0, x1 := b.Min.X+col*b.Dx()/gridCols, b.Min.X+(col+1)*b.Dx()/gridCols
			y0, y1 := b.Min.Y+row*b.Dy()/gridRows, b.Min.Y+(row+1)*b.Dy()/gridRows
			inked, seen := 0, 0
			for y := y0; y < y1; y += 2 {
				for x := x0; x < x1; x += 2 {
					seen++
					if far(at(x, y)) {
						inked++
					}
				}
			}
			cells[row][col] = seen > 0 && float64(inked)/float64(seen) >= inkShare
		}
	}
	return cells, true
}

// largestEmptyRect is the area, in cells, of the biggest rectangle without ink.
func largestEmptyRect(cells [gridRows][gridCols]bool) int {
	var heights [gridCols]int
	best := 0
	for row := 0; row < gridRows; row++ {
		for col := 0; col < gridCols; col++ {
			if cells[row][col] {
				heights[col] = 0
			} else {
				heights[col]++
			}
		}
		for from := 0; from < gridCols; from++ {
			low := heights[from]
			for to := from; to < gridCols && low > 0; to++ {
				low = min(low, heights[to])
				best = max(best, low*(to-from+1))
			}
		}
	}
	return best
}

// pageProblems judges one rendered slide: it has something on a fair share of the page, and no big empty block.
// Hero slides (cover, section, closing) are meant to be sparse and are not passed here.
func pageProblems(slide int, img image.Image) (out []qFinding, measured bool) {
	cells, ok := inkGrid(img)
	if !ok {
		return nil, false
	}
	ink := 0
	for _, row := range cells {
		for _, c := range row {
			if c {
				ink++
			}
		}
	}
	total := float64(gridCols * gridRows)
	switch share := float64(ink) / total; {
	case share < minInkCells:
		out = append(out, qFinding{slide, fmt.Sprintf("only %.0f%% of the page has anything on it, at least %.0f%%", share*100, minInkCells*100)})
	case share > maxInkCells:
		out = append(out, qFinding{slide, fmt.Sprintf("%.0f%% of the page is covered, at most %.0f%%", share*100, maxInkCells*100)})
	}
	if rect := float64(largestEmptyRect(cells)) / total; rect > maxBlankRect {
		out = append(out, qFinding{slide, fmt.Sprintf("one empty block takes %.0f%% of the page, at most %.0f%%", rect*100, maxBlankRect*100)})
	}
	return out, true
}
