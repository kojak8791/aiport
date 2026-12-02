package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestVisibleLenIgnoresANSI(t *testing.T) {
	p := painter{on: true}
	if got := visibleLen(p.s(sBCyan, "città") + " ok"); got != 8 {
		t.Errorf("visibleLen = %d, want 8", got)
	}
}

func TestTableAlignsColoredCells(t *testing.T) {
	p := painter{on: true}
	tb := &table{right: map[int]bool{1: true}}
	tb.add(p.s(sRed, "a"), "1", "x")
	tb.add("bbb", p.s(sGreen, "100"), "y")
	var b bytes.Buffer
	tb.write(&b, "")
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != 2 || visibleLen(lines[0]) != visibleLen(lines[1]) {
		t.Errorf("misaligned:\n%s", b.String())
	}
	// "a" padded to the width of "bbb", separator, "1" right-aligned to "100".
	if !strings.HasPrefix(lines[0], p.s(sRed, "a")+"      1  x") {
		t.Errorf("unexpected padding: %q", lines[0])
	}
}

func TestRelTime(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	ago := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	cases := []struct {
		t    *time.Time
		want string
	}{
		{nil, "-"},
		{ago(10 * time.Second), "just now"},
		{ago(5 * time.Minute), "5m ago"},
		{ago(3 * time.Hour), "3h ago"},
		{ago(30 * time.Hour), "yesterday"},
		{ago(4 * 24 * time.Hour), "4d ago"},
		{ago(28 * 24 * time.Hour), "Oct 23"},
		{ago(400 * 24 * time.Hour), "2025-10-16"},
	}
	for _, c := range cases {
		if got := relTime(c.t, now); got != c.want {
			t.Errorf("relTime = %q, want %q", got, c.want)
		}
	}
}

func TestAnimationFrames(t *testing.T) {
	for _, k := range []animKind{animTakeoff, animLanding} {
		for f := 0; f < animFrames; f++ {
			lines := renderFrame(k, f, "land · demo", painter{})
			if len(lines) != sceneH {
				t.Fatalf("frame %d has %d lines", f, len(lines))
			}
			if !strings.Contains(lines[sceneH-1], "land · demo") {
				t.Fatalf("frame %d lost the label", f)
			}
		}
	}
	// Takeoff ends with an empty sky, landing ends with the plane on the ground.
	if last := renderFrame(animTakeoff, animFrames-1, "x", painter{}); strings.TrimSpace(strings.Join(last[:sceneH-1], "")) != "" {
		t.Error("plane still visible at the end of the takeoff")
	}
	if last := renderFrame(animLanding, animFrames-1, "land · demo", painter{}); !strings.Contains(last[sceneH-2], `==__>`) {
		t.Error("plane not on the ground at the end of the landing")
	}
}

func TestPlayWhileErasesAndPropagatesErrors(t *testing.T) {
	var b bytes.Buffer
	ran := false
	if err := playWhile(&b, painter{}, animTakeoff, "x", func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("err=%v ran=%v", err, ran)
	}
	if !strings.HasSuffix(b.String(), strings.Repeat("\x1b[1A\x1b[2K", sceneH)+"\r\x1b[?25h") {
		t.Error("animation not erased or cursor not restored")
	}
	boom := errors.New("boom")
	if err := playWhile(&b, painter{}, animLanding, "x", func() error { return boom }); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func TestPlayWhileInterrupt(t *testing.T) {
	var sig chan<- os.Signal
	orig := notifyInterrupt
	notifyInterrupt = func(c chan<- os.Signal) { sig = c }
	defer func() { notifyInterrupt = orig }()

	// Ctrl-C after the work is over must not wait for it again (it used to hang).
	res := make(chan error, 1)
	go func() {
		res <- playWhile(&bytes.Buffer{}, painter{}, animTakeoff, "x", func() error {
			go func() { time.Sleep(3 * animDelay); sig <- os.Interrupt }()
			return nil
		})
	}()
	select {
	case err := <-res:
		if err != nil {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("playWhile hung after Ctrl-C")
	}

	// Ctrl-C while the work runs: the animation stops and its result is returned.
	stopped := errors.New("stopped")
	release := make(chan struct{})
	go func() {
		res <- playWhile(&bytes.Buffer{}, painter{}, animLanding, "x", func() error {
			sig <- os.Interrupt
			<-release
			return stopped
		})
	}()
	time.Sleep(2 * animDelay)
	close(release)
	if err := <-res; !errors.Is(err, stopped) {
		t.Errorf("err = %v, want the work's error", err)
	}
}
