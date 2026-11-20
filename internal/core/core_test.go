package core

import (
	"testing"
)

func TestEncodeProjectPath(t *testing.T) {
	cases := map[string]string{
		`C:\Develop\workspaces\Go\aiport`: "C--Develop-workspaces-Go-aiport",
		`c:\Develop\x`:                    "c--Develop-x",
		"/Users/a/dev/my.proj":            "-Users-a-dev-my-proj",
		"/Users/a/My Projects/città_1":    "-Users-a-My-Projects-citt--1",
		"/tmp/😀":                          "-tmp---",
	}
	for in, want := range cases {
		if got := EncodeProjectPath(in); got != want {
			t.Errorf("EncodeProjectPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeRemote(t *testing.T) {
	want := "github.com/kojak8791/stilo-editor"
	for _, in := range []string{
		"https://github.com/kojak8791/stilo-editor.git",
		"https://github.com/kojak8791/stilo-editor",
		"https://github.com/kojak8791/stilo-editor/",
		"https://user:token@GitHub.com/kojak8791/stilo-editor.git",
		"git@github.com:kojak8791/stilo-editor.git",
		"ssh://git@github.com/kojak8791/stilo-editor.git",
		"ssh://git@github.com:22/kojak8791/stilo-editor.git",
		"  git@github.com:kojak8791/stilo-editor  ",
	} {
		if got := NormalizeRemote(in); got != want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NormalizeRemote(""); got != "" {
		t.Errorf("empty remote: %q", got)
	}
}

func TestRewriteWindowsToUnix(t *testing.T) {
	rw, err := NewRewriter(Mapping{From: `C:\Users\a\stilo`, FromStyle: StyleWindows, To: "/Users/a/dev/stilo", ToStyle: StyleUnix})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ in, want string }{
		{`C:\Users\a\stilo`, "/Users/a/dev/stilo"},
		{`C:\Users\a\stilo\`, "/Users/a/dev/stilo/"},
		{`C:\Users\a\stilo\src\x.ts`, "/Users/a/dev/stilo/src/x.ts"},
		{`c:\users\A\STILO\src\x.ts`, "/Users/a/dev/stilo/src/x.ts"},
		{`C:/Users/a/stilo/src/x.ts`, "/Users/a/dev/stilo/src/x.ts"},
		{`C:\\Users\\a\\stilo\\src\\x.ts`, "/Users/a/dev/stilo/src/x.ts"},
		{`see C:\Users\a\stilo\src\x.ts:12 and C:\Users\a\stilo\b\c.ts.`, "see /Users/a/dev/stilo/src/x.ts:12 and /Users/a/dev/stilo/b/c.ts."},
		{"`C:\\Users\\a\\stilo\\src\\a b.ts`", "`/Users/a/dev/stilo/src/a b.ts`"},
		{`file:///C:/Users/a/stilo/README.md`, "file:///Users/a/dev/stilo/README.md"},
		// untouched: outside the root, sibling folders, other drives
		{`C:\Users\a\stilo-old\x.ts`, `C:\Users\a\stilo-old\x.ts`},
		{`C:\Users\a\stilo2`, `C:\Users\a\stilo2`},
		{`C:\Users\a\other\x.ts`, `C:\Users\a\other\x.ts`},
		{`D:\Users\a\stilo\x.ts`, `D:\Users\a\stilo\x.ts`},
		{`XC:\Users\a\stilo`, `XC:\Users\a\stilo`},
		{`no paths here`, `no paths here`},
	}
	for _, c := range cases {
		got, _ := rw.Rewrite(c.in)
		if got != c.want {
			t.Errorf("Rewrite(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}

func TestRewriteUnixToWindows(t *testing.T) {
	rw, err := NewRewriter(Mapping{From: "/Users/a/dev/stilo", FromStyle: StyleUnix, To: `C:\Users\a\stilo`, ToStyle: StyleWindows})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ in, want string }{
		{"/Users/a/dev/stilo/src/x.ts", `C:\Users\a\stilo\src\x.ts`},
		{"cd /Users/a/dev/stilo && ls", `cd C:\Users\a\stilo && ls`},
		{"/Users/a/dev/STILO/x", "/Users/a/dev/STILO/x"}, // Unix is case-sensitive
		{"/other/Users/a/dev/stilo/x", "/other/Users/a/dev/stilo/x"},
		{"/Users/a/dev/stilo-old/x", "/Users/a/dev/stilo-old/x"},
	}
	for _, c := range cases {
		got, _ := rw.Rewrite(c.in)
		if got != c.want {
			t.Errorf("Rewrite(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
	if got, _ := rw.RewriteRelative("src/a/b.ts"); got != `src\a\b.ts` {
		t.Errorf("RewriteRelative = %q", got)
	}
}

func TestRewriterRefusesRoot(t *testing.T) {
	if _, err := NewRewriter(Mapping{From: `C:\`, FromStyle: StyleWindows, To: "/x", ToStyle: StyleUnix}); err == nil {
		t.Error("expected error for drive root")
	}
	if _, err := NewRewriter(Mapping{From: "/", FromStyle: StyleUnix, To: "/x", ToStyle: StyleUnix}); err == nil {
		t.Error("expected error for /")
	}
}

func TestRewriteJSONPreservesEverythingElse(t *testing.T) {
	rw, _ := NewRewriter(Mapping{From: `C:\p`, FromStyle: StyleWindows, To: "/home/u/p", ToStyle: StyleUnix})
	in := `{"z":1,"cwd":"C:\\p\\src","n":1.50e3,"html":"<a>&</a>","u":"\u00e8","nested":{"snapshot":{"trackedFileBackups":{"src\\a.ts":{"x":null}}}},"trackingPath":"src\\b.ts","other":"src\\c.ts"}`
	want := `{"z":1,"cwd":"/home/u/p/src","n":1.50e3,"html":"<a>&</a>","u":"\u00e8","nested":{"snapshot":{"trackedFileBackups":{"src/a.ts":{"x":null}}}},"trackingPath":"src/b.ts","other":"src\\c.ts"}`
	got, changed := rw.rewriteLine([]byte(in))
	if !changed || string(got) != want {
		t.Errorf("rewriteLine\n got  %s\n want %s", got, want)
	}
	same := `{"a":"nothing","b":[1,"x"]}`
	if got, changed := rw.rewriteLine([]byte(same)); changed || string(got) != same {
		t.Errorf("unchanged line modified: %s", got)
	}
}

func TestScanSessionDedupAndTolerance(t *testing.T) {
	s, err := ScanSession("../../testdata/windows-session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	// msg_A appears twice with the same usage: counted once.
	want := TokenUsage{Input: 15, Output: 27, CacheCreation: 100, CacheRead: 1050}
	if s.Tokens != want {
		t.Errorf("tokens = %+v, want %+v", s.Tokens, want)
	}
	if s.AssistantMessages != 2 {
		t.Errorf("assistant messages = %d, want 2", s.AssistantMessages)
	}
	if s.UserPrompts != 2 {
		t.Errorf("user prompts = %d, want 2", s.UserPrompts)
	}
	if len(s.Warnings) != 1 {
		t.Errorf("warnings = %v, want 1 malformed line", s.Warnings)
	}
	if s.Title != "Demo session" {
		t.Errorf("title = %q", s.Title)
	}
	if len(s.Models) != 2 {
		t.Errorf("models = %v", s.Models)
	}
	if got := dominantCWD(s.cwds, "C--Users-dev-work-demo"); got != `C:\Users\dev\work\demo` {
		t.Errorf("dominant cwd = %q", got)
	}
}
