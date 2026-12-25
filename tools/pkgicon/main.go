// pkgicon — AppDir 图标 pulse-pro.png 256x256（Go stdlib；appimagetool 硬要求）。
// ECG 脉冲折线（63,185,80）+ 深底（13,17,23）+ 边框（48,54,61）。
package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
)

func seg(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA, w int) {
	steps := int(math.Max(math.Abs(float64(x1-x0)), math.Abs(float64(y1-y0))))
	if steps == 0 {
		steps = 1
	}
	half := w / 2
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := x0 + int(float64(x1-x0)*t)
		y := y0 + int(float64(y1-y0)*t)
		for dx := -half; dx <= half; dx++ {
			for dy := -half; dy <= half; dy++ {
				img.Set(x+dx, y+dy, c)
			}
		}
	}
}

func main() {
	out := "packaging/appimage/pulse-pro.png"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	const W = 256
	img := image.NewRGBA(image.Rect(0, 0, W, W))
	bg := color.RGBA{13, 17, 23, 255}
	border := color.RGBA{48, 54, 61, 255}
	green := color.RGBA{63, 185, 80, 255}
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 0, W, 8), &image.Uniform{border}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, W-8, W, W), &image.Uniform{border}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 0, 8, W), &image.Uniform{border}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(W-8, 0, W, W), &image.Uniform{border}, image.Point{}, draw.Src)
	pts := [][2]int{{20, 140}, {70, 140}, {90, 100}, {110, 180}, {130, 60},
		{150, 200}, {170, 120}, {190, 140}, {236, 140}}
	for i := 0; i+1 < len(pts); i++ {
		seg(img, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], green, 10)
	}
	f, err := os.Create(out)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		panic(err)
	}
}
