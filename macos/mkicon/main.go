// mkicon makes the white background around the app icon transparent.
//
//	go run ./macos/mkicon in.png out.png
//
// It flood-fills near-white pixels inward from the corners, then softens the
// edge by deriving alpha from how far each boundary pixel is from white.
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
)

const (
	white = 235 // min channel value that counts as background
	ring  = 2   // px of antialiased edge to soften past the fill
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: mkicon in.png out.png")
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	src, err := png.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}

	minc := func(x, y int) uint8 {
		c := img.NRGBAAt(x, y)
		return min(c.R, c.G, c.B)
	}

	// dist[i] = 0 for background, 1..ring for the edge band, -1 otherwise.
	dist := make([]int, w*h)
	for i := range dist {
		dist[i] = -1
	}
	var queue []int
	for _, p := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		i := p[1]*w + p[0]
		if minc(p[0], p[1]) >= white && dist[i] < 0 {
			dist[i] = 0
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		x, y := i%w, i/w
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= h {
				continue
			}
			j := ny*w + nx
			if dist[j] >= 0 {
				continue
			}
			switch {
			case dist[i] == 0 && minc(nx, ny) >= white:
				dist[j] = 0
			case dist[i] < ring:
				dist[j] = dist[i] + 1
			default:
				continue
			}
			queue = append(queue, j)
		}
	}

	for i, d := range dist {
		x, y := i%w, i/w
		c := img.NRGBAAt(x, y)
		switch {
		case d == 0:
			img.SetNRGBA(x, y, color.NRGBA{})
		case d > 0:
			// Treat the pixel as foreground blended over white and recover
			// the alpha from how much white shows through.
			a := 255 - int(min(c.R, c.G, c.B))
			if a > 0 {
				un := func(v uint8) uint8 { return uint8((int(v) - (255 - a)) * 255 / a) }
				img.SetNRGBA(x, y, color.NRGBA{un(c.R), un(c.G), un(c.B), uint8(a)})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}

	out, err := os.Create(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(out, img); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
