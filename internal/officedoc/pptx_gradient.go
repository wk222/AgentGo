package officedoc

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// What is behind a piece of text is not always one colour: a gradient runs from one to another, and a translucent
// panel shows what lies under it. The helpers here turn those into the few colours the text can actually sit on.

type gradStop struct {
	pos   float64 // 0..1
	color string  // #RRGGBB
}

// lerpHex is the colour a fraction t of the way from a to b, both #RRGGBB.
func lerpHex(a, b string, t float64) string {
	ar, ag, ab := hexRGB(strings.TrimPrefix(a, "#"))
	br, bg, bb := hexRGB(strings.TrimPrefix(b, "#"))
	m := func(x, y float64) int { return int(math.Round(x + (y-x)*t)) }
	return fmt.Sprintf("#%02X%02X%02X", m(ar, br), m(ag, bg), m(ab, bb))
}

// gradColor is the colour of the gradient at position t (0..1).
func gradColor(stops []gradStop, t float64) string {
	if len(stops) == 0 {
		return ""
	}
	s := append([]gradStop(nil), stops...)
	sort.SliceStable(s, func(i, j int) bool { return s[i].pos < s[j].pos })
	if t <= s[0].pos {
		return s[0].color
	}
	for i := 1; i < len(s); i++ {
		if t <= s[i].pos {
			span := s[i].pos - s[i-1].pos
			if span <= 0 {
				return s[i].color
			}
			return lerpHex(s[i-1].color, s[i].color, (t-s[i-1].pos)/span)
		}
	}
	return s[len(s)-1].color
}

// gradientBehind lists the colours of a gradient filling box g that a text box inside it sits on, sampled at the
// text's corners and centre. A linear gradient runs at angle deg (clockwise from the x axis, as DrawingML has it);
// a radial one, or one that cannot be placed, gives every stop, which is the careful reading.
func gradientBehind(stops []gradStop, radial bool, deg float64, g, text qBox) []string {
	if radial || g.w <= 0 || g.h <= 0 {
		var all []string
		for _, s := range stops {
			all = append(all, s.color)
		}
		return all
	}
	rad := deg * math.Pi / 180
	dx, dy := math.Cos(rad), math.Sin(rad)
	length := math.Abs(g.w*dx) + math.Abs(g.h*dy)
	if length == 0 {
		return nil
	}
	cx, cy := g.x+g.w/2, g.y+g.h/2
	var out []string
	for _, p := range [][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {0.5, 0.5}} {
		px, py := text.x+text.w*p[0], text.y+text.h*p[1]
		t := ((px-cx)*dx+(py-cy)*dy)/length + 0.5
		out = append(out, gradColor(stops, t))
	}
	return out
}

// worstContrast is the lowest contrast of colour against any of the backgrounds, and the background it is lowest on.
func worstContrast(color string, backgrounds []string) (ratio float64, on string) {
	ratio = math.MaxFloat64
	for _, b := range backgrounds {
		if r := contrastRatio(color, b); r < ratio {
			ratio, on = r, b
		}
	}
	return ratio, on
}
