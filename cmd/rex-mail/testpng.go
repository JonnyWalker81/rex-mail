package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
)

// testPNG is a 128x64 picture of four coloured quarters with a white diagonal,
// which shows at a glance whether an image is whole and the right way up.
var testPNG = sync.OnceValue(func() []byte {
	const width, height = 128, 64
	quarters := [2][2]color.RGBA{
		{{220, 50, 47, 255}, {133, 153, 0, 255}},
		{{38, 139, 210, 255}, {181, 137, 0, 255}},
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			c := quarters[y*2/height][x*2/width]
			if d := x - y*2; d >= -3 && d <= 3 {
				c = color.RGBA{255, 255, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err) // encoding an in-memory RGBA image cannot fail
	}
	return b.Bytes()
})
