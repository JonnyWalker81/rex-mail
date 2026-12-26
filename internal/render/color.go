package render

import (
	"math"
	"strconv"
	"strings"

	"rex-mail/internal/term"
)

type rgb struct{ r, g, b uint8 }

var (
	black = rgb{0, 0, 0}
	white = rgb{255, 255, 255}

	// The terminal's own background is not known. These stand in for it.
	darkPage  = rgb{30, 30, 30}
	lightPage = white
)

// readable is the least contrast that text keeps its own colour at (WCAG AA for
// large text).
const readable = 3

var namedColors = map[string]rgb{
	"black": black, "white": white, "red": {255, 0, 0}, "green": {0, 128, 0},
	"blue": {0, 0, 255}, "yellow": {255, 255, 0}, "orange": {255, 165, 0},
	"purple": {128, 0, 128}, "gray": {128, 128, 128}, "grey": {128, 128, 128},
	"silver": {192, 192, 192}, "maroon": {128, 0, 0}, "olive": {128, 128, 0},
	"lime": {0, 255, 0}, "aqua": {0, 255, 255}, "teal": {0, 128, 128},
	"navy": {0, 0, 128}, "fuchsia": {255, 0, 255},
}

// parseColor reads a CSS or HTML colour: a name, #rgb, #rrggbb or rgb(). It
// returns nil for anything else, and for a colour that is mostly see-through.
func parseColor(s string) *rgb {
	s = strings.ToLower(strings.TrimSpace(s))
	if c, ok := namedColors[s]; ok {
		return &c
	}
	if args, ok := strings.CutPrefix(s, "rgb"); ok {
		fields := strings.FieldsFunc(strings.Trim(args, "a()"), func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
		if len(fields) < 3 {
			return nil
		}
		if len(fields) > 3 {
			if alpha, err := strconv.ParseFloat(fields[3], 64); err == nil && alpha < 0.5 {
				return nil
			}
		}
		var v [3]uint8
		for i := range v {
			n, err := strconv.Atoi(fields[i])
			if err != nil {
				return nil
			}
			v[i] = uint8(min(max(n, 0), 255))
		}
		return &rgb{v[0], v[1], v[2]}
	}
	hex, hashed := strings.CutPrefix(s, "#")
	if len(hex) == 3 && hashed {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil || len(hex) != 6 {
		return nil
	}
	return &rgb{uint8(n >> 16), uint8(n >> 8), uint8(n)}
}

func (c rgb) term() term.Color { return term.RGB(c.r, c.g, c.b) }

func (c rgb) luminance() float64 {
	channel := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.r) + 0.7152*channel(c.g) + 0.0722*channel(c.b)
}

// contrast is the WCAG contrast ratio of two colours, from 1 to 21.
func contrast(a, b rgb) float64 {
	hi, lo := a.luminance(), b.luminance()
	if hi < lo {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05)
}

// neutral reports whether a background is as good as a plain page.
func (c rgb) neutral() bool {
	return min(c.r, c.g, c.b) >= 0xF0 || max(c.r, c.g, c.b) <= 0x20
}
