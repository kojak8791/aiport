package main

import (
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"
)

const tagline = "move Claude Code sessions between machines"

// cmdVersion prints the version. On a terminal it shows the full logo;
// otherwise a single line that scripts can parse.
func (a *app) cmdVersion(args []string) error {
	fs := a.newFlags("version", "version [--json]")
	c := addCommon(fs, true)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	a.setup(c)
	if len(pos) > 0 {
		return usageError{"version takes no arguments"}
	}
	claude := a.claudeVersion()
	if *c.json {
		return a.printJSON(map[string]string{
			"version": version, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "claudeCode": claude,
		})
	}
	if !a.out.on {
		fmt.Fprintf(a.stdout, "aiport %s\n", version)
		return nil
	}
	writeLogo(a.stdout, a.out, claude, a.anim)
	return nil
}

// color256 is a foreground color from the 256-color palette, supported by
// every modern terminal (including macOS Terminal, which lacks truecolor).
func color256(n int) style { return style(fmt.Sprintf("\x1b[38;5;%dm", n)) }

var banner = []string{
	` █████╗ ██╗██████╗  ██████╗ ██████╗ ████████╗`,
	`██╔══██╗██║██╔══██╗██╔═══██╗██╔══██╗╚══██╔══╝`,
	`███████║██║██████╔╝██║   ██║██████╔╝   ██║   `,
	`██╔══██║██║██╔═══╝ ██║   ██║██╔══██╗   ██║   `,
	`██║  ██║██║██║     ╚██████╔╝██║  ██║   ██║   `,
	`╚═╝  ╚═╝╚═╝╚═╝      ╚═════╝ ╚═╝  ╚═╝   ╚═╝   `,
}

// gradient goes from cyan to magenta.
var gradient = []int{51, 45, 39, 33, 63, 99, 135, 171, 207}

var tower = []string{
	` .---.`,
	`|o o o|`,
	` '---'`,
	`  | |`,
	`  | |`,
	`  | |`,
}

var sky = []string{
	`    .         *             .        `,
	`        *             .          .   `,
}

const (
	logoIndent = "  "
	towerCol   = 40 // column of the tower in the scene
	logoWidth  = 50 // runway length
)

// renderBanner paints the block letters with a horizontal gradient; the
// box-drawing "shadow" is dimmer than the blocks.
func renderBanner(p painter) []string {
	out := make([]string, len(banner))
	for i, line := range banner {
		runes := []rune(line)
		var b strings.Builder
		for c, r := range runes {
			g := gradient[c*len(gradient)/len(runes)]
			switch {
			case r == ' ':
				b.WriteRune(r)
			case r == '█':
				b.WriteString(p.s(color256(g), string(r)))
			default:
				b.WriteString(p.s(color256(60), string(r)))
			}
		}
		out[i] = b.String()
	}
	return out
}

// renderScene draws the sky, the plane parked on the runway and the tower.
func renderScene(p painter) []string {
	rows := len(tower)
	planeTop := rows - len(planeSprite)
	var out []string
	for i := 0; i < rows; i++ {
		left := ""
		switch {
		case i >= planeTop:
			left = p.s(sBWhite, planeSprite[i-planeTop])
		case i < len(sky):
			left = p.s(sGray, sky[i])
		}
		pad := towerCol - visibleLen(left)
		t := tower[i]
		if i == 1 {
			t = p.s(sGray, "|") + p.s(color256(220), "o o o") + p.s(sGray, "|")
		} else {
			t = p.s(sGray, t)
		}
		out = append(out, left+strings.Repeat(" ", max(pad, 1))+t)
	}
	return append(out, p.s(sGray, strings.Repeat("═", logoWidth)))
}

// runwayLights renders the edge lights; lit is the index of the brightest
// one, or -1 for all on.
func runwayLights(p painter, lit int) string {
	var b strings.Builder
	for i := 0; i*4 < logoWidth; i++ {
		c := 214 // amber
		switch {
		case lit < 0:
		case i == lit:
			c = 231 // white flash
		case i < lit:
			c = 214
		default:
			c = 238 // still off
		}
		b.WriteString(p.s(color256(c), "•"))
		if (i+1)*4 < logoWidth {
			b.WriteString("   ")
		}
	}
	return b.String()
}

func writeLogo(w io.Writer, p painter, claude string, animate bool) {
	var b strings.Builder
	b.WriteString("\n")
	for _, l := range renderBanner(p) {
		b.WriteString(logoIndent + l + "\n")
	}
	b.WriteString("\n")
	for _, l := range renderScene(p) {
		b.WriteString(logoIndent + l + "\n")
	}
	io.WriteString(w, b.String())

	n := (logoWidth + 3) / 4
	if animate {
		io.WriteString(w, "\x1b[?25l")
		for i := 0; i <= n; i++ {
			fmt.Fprintf(w, "\r%s%s", logoIndent, runwayLights(p, i))
			time.Sleep(45 * time.Millisecond)
		}
		io.WriteString(w, "\x1b[?25h")
	}
	fmt.Fprintf(w, "\r%s%s\n\n", logoIndent, runwayLights(p, -1))

	claudeInfo := p.s(sGray, "claude code not found in PATH")
	if claude != "" {
		claudeInfo = p.s(sGray, "claude code ") + claude
	}
	sep := p.s(sGray, " · ")
	fmt.Fprintf(w, "%s%s %s%s%s\n", logoIndent, p.s(sBCyan, "aiport"), p.s(sBold, version), sep, p.s(sDim, tagline))
	fmt.Fprintf(w, "%s%s%s%s\n\n", logoIndent,
		p.s(sGray, fmt.Sprintf("%s · %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)), sep, claudeInfo)
}
