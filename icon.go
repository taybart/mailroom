package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// icon draws a template (black + alpha) envelope for the menubar, so it
// needs no asset files and adapts to light and dark menubars. pip adds a
// dot in the top right corner to ask for attention.
func icon(pip bool) []byte {
	const size = 36
	type seg struct{ x0, y0, x1, y1 float64 }
	l, r, t, b := 4.0, 32.0, 9.0, 27.0
	segs := []seg{
		{l, t, r, t}, {r, t, r, b}, {r, b, l, b}, {l, b, l, t}, // body
		{l, t, 18, 19}, {18, 19, r, t}, // flap
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			d := math.Inf(1)
			for _, s := range segs {
				d = math.Min(d, distToSeg(px, py, s.x0, s.y0, s.x1, s.y1))
			}
			// 2.5px stroke with a 1px antialiased edge.
			a := math.Max(0, math.Min(1, 1.75-d))
			if pip {
				// A filled dot, with a gap cut into the envelope around it.
				dd := math.Hypot(px-29, py-8)
				switch {
				case dd < 6:
					a = math.Max(0, math.Min(1, 5.5-dd))
				case dd < 8:
					a *= math.Max(0, math.Min(1, dd-7))
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{A: uint8(a * 255)})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func distToSeg(px, py, x0, y0, x1, y1 float64) float64 {
	dx, dy := x1-x0, y1-y0
	t := ((px-x0)*dx + (py-y0)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
}
