package main

import (
	"embed"

	"github.com/egoist/mygo/ui"
)

// Icons from Lucide (https://lucide.dev, ISC license, see icons/LICENSE),
// stored as they are published.
//
//go:embed icons/*.svg
var iconFiles embed.FS

func icon(name string) *ui.SVG {
	data, err := iconFiles.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

var (
	icRepo      = icon("folder-git-2")
	icMissing   = icon("folder-x")
	icReveal    = icon("folder-open")
	icClones    = icon("copy")
	icSessions  = icon("messages-square")
	icExport    = icon("plane-takeoff")
	icImport    = icon("plane-landing")
	icRefresh   = icon("refresh-cw")
	icMemory    = icon("brain")
	icOK        = icon("circle-check")
	icError     = icon("circle-x")
	icInfo      = icon("info")
	icClose     = icon("x")
	icClock     = icon("clock")
	icModel     = icon("cpu")
	icTokens    = icon("coins")
	icSize      = icon("hard-drive")
	icBranch    = icon("git-branch")
	icRemote    = icon("link")
	icRead      = icon("file-text")
	icTerminal  = icon("terminal")
	icUser      = icon("user")
	icAssistant = icon("bot")
	icTool      = icon("wrench")
	icThinking  = icon("sparkles")
	icImage     = icon("image")
	icBack      = icon("chevron-left")
	icPackage   = icon("package")
	icLoading   = icon("loader-circle")
)
