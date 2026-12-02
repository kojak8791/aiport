// Command makeicon draws the app icon, resources/icon.png, from the Lucide
// plane the app shows in its sidebar. Run it from gui/:
//
//	go run ./tools/makeicon
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

const (
	canvas = 1024 // the whole image
	body   = 824  // the rounded square, as macOS's icon grid has it
	radius = 185
)

func main() {
	svg, err := os.ReadFile(filepath.Join("icons", "plane-takeoff.svg"))
	if err != nil {
		log.Fatal(err)
	}
	plane := ui.MustParseSVG(svg)
	draw := func(bg ui.Color) *image.RGBA {
		return ui.Render(func(c *ui.Context) {
			ui.Column(c).Fill().Center().Background(bg).Children(func() {
				ui.Box(c).Size(body, body).Radius(radius).
					LinearGradient(ui.LinearGradient{From: ui.Hex("#38bdf8"), To: ui.Hex("#1e3a8a"), Angle: 160, Oklab: true}).
					Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 55)).
					Center().Children(func() {
					ui.Icon(c, plane).Size(540, 540).TextColor(ui.Hex("#ffffff"))
				})
			})
		}, canvas, canvas, 1)
	}
	img := unmatte(draw(ui.Hex("#000000")), draw(ui.Hex("#ffffff")))
	if err := os.MkdirAll("resources", 0o755); err != nil {
		log.Fatal(err)
	}
	f, err := os.Create(filepath.Join("resources", "icon.png"))
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		log.Fatal(err)
	}
}

// unmatte recovers a transparent image from the same picture drawn over
// black and over white: where they differ, the picture lets the background
// through, and the difference is how much.
func unmatte(black, white *image.RGBA) *image.NRGBA {
	b := black.Bounds()
	out := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			k, w := black.RGBAAt(x, y), white.RGBAAt(x, y)
			// alpha = 1 - (white - black), averaged over the channels.
			diff := (int(w.R) - int(k.R) + int(w.G) - int(k.G) + int(w.B) - int(k.B)) / 3
			a := max(0, min(255, 255-diff))
			if a == 0 {
				continue
			}
			unpre := func(v uint8) uint8 { return uint8(min(255, int(v)*255/a)) }
			out.SetNRGBA(x, y, color.NRGBA{unpre(k.R), unpre(k.G), unpre(k.B), uint8(a)})
		}
	}
	return out
}
