// Command makeicon draws the app icon, resources/icon.png: the ASCII plane
// of the command-line tool on its runway, with a trail and stars drawn
// around it. Run it from gui/:
//
//	go run ./tools/makeicon
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

const (
	canvas = 1024 // the whole image
	body   = 824  // the rounded square, as macOS's icon grid has it
	radius = 185
	font   = "SF Mono, Menlo, monospace"
	weight = 800          // Heavy, where the font has it
	size   = 100          // font size of the plane: it fills the width
	cellW  = size * 0.602 // the monospace advance: a terminal's cell
	cellH  = size * 1.15
	// bolden draws each character again around its place, this far, to
	// thicken the strokes beyond the font's heaviest weight.
	bolden = 5

	groundY = 650 // top of the runway, in the rounded square
)

// Colors: a warm orange sky, lighter at the top, a near-black gray plane
// and runway, cream stars and trail.
var (
	skyTop    = ui.Hex("#fbae6b")
	skyBottom = ui.Hex("#ea6c2c")
	ink       = ui.Hex("#1f2023")
	cream     = ui.Hex("#fff6e8")
)

// plane is the ASCII plane of the command-line tool (planeSprite in
// cmd/aiport/anim.go): keep them in step.
var plane = []string{` _`, `| \______`, `'-=__==__>`}

// offsets are where each character is drawn: its place and a ring around
// it. The colors are opaque, so that the copies do not darken each other.
var offsets = func() [][2]float32 {
	out := [][2]float32{{0, 0}}
	for i := range 12 {
		a := float64(i) * math.Pi / 6
		out = append(out, [2]float32{bolden * float32(math.Cos(a)), bolden * float32(math.Sin(a))})
	}
	return out
}()

// ascii draws lines of text at (x, y) on a grid of fixed cells, as a
// terminal does: spaces keep their width, which text layout would trim.
func ascii(c *ui.Context, lines []string, x, y float32, col ui.Color) {
	for row, line := range lines {
		for i, r := range []rune(line) {
			if r == ' ' {
				continue
			}
			for _, o := range offsets {
				ui.Box(c).Absolute().Left(x+float32(i)*cellW+o[0]).Top(y+float32(row)*cellH+o[1]).Size(cellW, cellH).Center().Children(func() {
					ui.Text(c, string(r)).Font(font).FontSize(size).FontWeight(weight).TextColor(col)
				})
			}
		}
	}
}

// star draws an asterisk centered at (x, y): three rounded bars, turned by
// 60 degrees from each other.
func star(c *ui.Context, x, y, length, thickness float32, col ui.Color) {
	for _, deg := range []float32{90, 30, -30} {
		ui.Box(c).Absolute().Left(x-length/2).Top(y-thickness/2).Size(length, thickness).Radius(thickness / 2).Background(col).Rotate(deg)
	}
}

// dot draws a round dot centered at (x, y).
func dot(c *ui.Context, x, y, d float32, col ui.Color) {
	ui.Box(c).Absolute().Left(x-d/2).Top(y-d/2).Size(d, d).Radius(d / 2).Background(col)
}

func main() {
	cols := 0
	for _, l := range plane {
		cols = max(cols, len([]rune(l)))
	}
	planeW := float32(cols) * cellW
	planeX := (body-planeW)/2 + 50         // right of center, room for the trail
	planeY := float32(groundY-3*cellH) - 6 // just above the runway
	trailY := float32(groundY) - 34        // along the runway, behind the plane
	draw := func(bg ui.Color) *image.RGBA {
		return ui.Render(func(c *ui.Context) {
			ui.Column(c).Fill().Center().Background(bg).Children(func() {
				ui.Box(c).Size(body, body).Radius(radius).
					LinearGradient(ui.LinearGradient{From: skyTop, To: skyBottom, Angle: 160, Oklab: true}).
					Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.22)).
					Children(func() {
						star(c, 600, 170, 110, 28, cream)
						star(c, 290, 215, 70, 20, cream)
						dot(c, 450, 120, 20, cream)

						// The trail: dots that fade and shrink behind the plane.
						for i, d := range []float32{26, 19, 13} {
							a := 0.95 - 0.25*float32(i)
							dot(c, planeX-24-float32(i)*36, trailY, d, ui.RGBA(255, 246, 232, a))
						}
						ascii(c, plane, planeX, planeY, ink)
						ui.Box(c).Absolute().Left(92).Top(groundY).Size(body-184, 26).Radius(13).Background(ink)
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
