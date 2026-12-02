package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
)

// The plane, facing right, seen from the side: the wing is the "==" along
// the fuselage, which rests directly on the runway.
var planeSprite = []string{
	` _`,
	`| \______`,
	`'-=__==__>`,
}

const (
	sceneH     = 7 // rows; the last one is the runway
	runwayLen  = 40
	animFrames = 34
	animDelay  = 40 * time.Millisecond
)

type animKind int

const (
	animTakeoff animKind = iota
	animLanding
)

// cell is one character of the scene with its style.
type cell struct {
	r  rune
	st style
}

type scene [][]cell

func newScene(width int) scene {
	s := make(scene, sceneH)
	for i := range s {
		s[i] = make([]cell, width)
	}
	return s
}

func (s scene) put(row, col int, text string, st style) {
	if row < 0 || row >= len(s) {
		return
	}
	i := 0
	for _, r := range text {
		c := col + i
		i++
		if c < 0 || c >= len(s[row]) || r == ' ' {
			continue
		}
		s[row][c] = cell{r, st}
	}
}

// takeoffPos is the plane position at frame t of the takeoff: horizontal
// offset and height above the runway. It accelerates, then climbs.
func takeoffPos(t int) (x float64, lift int) {
	ft := float64(t)
	x = 0.03*ft*ft + 0.4*ft
	if t > 14 {
		lift = (t - 14) / 3
	}
	return x, lift
}

// framePos returns the plane position for an animation frame.
func framePos(kind animKind, t int) (x int, lift int, speed float64) {
	if kind == animTakeoff {
		fx, l := takeoffPos(t)
		nx, _ := takeoffPos(t + 1)
		return int(fx), l, nx - fx
	}
	// Landing is the takeoff played backwards in time and mirrored, so the
	// plane still flies left to right while descending and braking.
	s := animFrames - 1 - t
	end, _ := takeoffPos(animFrames - 1)
	fx, l := takeoffPos(s)
	px, _ := takeoffPos(max(s-1, 0))
	return int((end - fx) * 0.8), l, (fx - px) * 0.8
}

// renderFrame draws one frame of the animation as text lines.
func renderFrame(kind animKind, t int, label string, p painter) []string {
	sc := newScene(runwayLen + 2 + visibleLen(label))
	ground := sceneH - 1
	x, lift, speed := framePos(kind, t)
	top := ground - len(planeSprite) - lift
	for i, line := range planeSprite {
		sc.put(top+i, x, line, sBWhite)
	}
	body := top + 2 // row of the fuselage bottom
	switch {
	case lift > 0:
		sc.put(body, x-5, "~ ~", sGray)
	case speed > 0.8:
		sc.put(ground-1, x-3, ". .", sGray)
	case speed > 0.2:
		sc.put(ground-1, x-1, ".", sGray)
	}
	sc.put(ground, 0, strings.Repeat("═", runwayLen), sGray)
	for i := 4; i < runwayLen; i += 8 {
		sc.put(ground, i, "══", sDim)
	}
	sc.put(ground, runwayLen+2, label, sBCyan)

	lines := make([]string, sceneH)
	for r := 0; r < sceneH; r++ {
		var b strings.Builder
		var cur style
		var run strings.Builder
		flush := func() {
			if run.Len() > 0 {
				b.WriteString(p.s(cur, run.String()))
				run.Reset()
			}
		}
		for c := 0; c < len(sc[r]); c++ {
			ce := sc[r][c]
			if ce.r == 0 {
				ce = cell{' ', ""}
			}
			if ce.st != cur {
				flush()
				cur = ce.st
			}
			run.WriteRune(ce.r)
		}
		flush()
		lines[r] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// notifyInterrupt relays Ctrl-C to c; tests replace it.
var notifyInterrupt = func(c chan<- os.Signal) { signal.Notify(c, os.Interrupt) }

// playWhile runs work while an animation plays on w, waits for both, and
// erases the animation so that only the real output remains. On Ctrl-C the
// animation stops at once; work is expected to watch its own context.
func playWhile(w io.Writer, p painter, kind animKind, label string, work func() error) error {
	sig := make(chan os.Signal, 1)
	notifyInterrupt(sig)
	defer signal.Stop(sig)

	done := make(chan error, 1)
	go func() { done <- work() }()

	fmt.Fprint(w, "\x1b[?25l") // hide cursor
	defer fmt.Fprint(w, "\x1b[?25h")

	drawn := false
	draw := func(lines []string) {
		var b strings.Builder
		if drawn {
			fmt.Fprintf(&b, "\x1b[%dA", sceneH)
		}
		for _, l := range lines {
			b.WriteString("\r\x1b[2K")
			b.WriteString(l)
			b.WriteString("\n")
		}
		io.WriteString(w, b.String())
		drawn = true
	}
	erase := func() {
		if drawn {
			io.WriteString(w, strings.Repeat("\x1b[1A\x1b[2K", sceneH)+"\r")
		}
	}

	var err error
	finished := false
	tick := time.NewTicker(animDelay)
	defer tick.Stop()
	for t := 0; ; {
		if t < animFrames {
			draw(renderFrame(kind, t, label, p))
			t++
		}
		if finished && t >= animFrames {
			break
		}
		select {
		case err = <-done:
			finished = true
			if err != nil { // fail fast, no need to finish the show
				erase()
				return err
			}
		case <-sig:
			// The work is cancelled through its context: wait for it to
			// clean up (e.g. remove a partial package) and report.
			erase()
			if finished { // the work is already over: just stop the show
				return err
			}
			return <-done
		case <-tick.C:
		}
	}
	time.Sleep(3 * animDelay) // let the last frame be seen
	erase()
	return err
}
