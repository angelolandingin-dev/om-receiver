package main

import (
	"embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

// Build-time variables overridden via -ldflags in CI releases.
var (
	AppVersion = "0.7.10"
	RepoOwner  = "angelolandingin-dev"
	RepoName   = "outpost"
)

func main() {
	waitForUpdate := false
	for _, arg := range os.Args[1:] {
		if arg == "--updated" {
			waitForUpdate = true
			break
		}
	}
	if !AcquireSingleInstance("Outpost", waitForUpdate) {
		return
	}
	defer ReleaseSingleInstance()

	cleanupOldBinary()
	InitWindowsAppIdentity()

	app := NewApp()

	err := wails.Run(&options.App{
		Title:            "Outpost",
		Width:            1140,
		Height:           760,
		MinWidth:         820,
		MinHeight:        540,
		Frameless:        true,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 12, G: 13, B: 16, A: 255},
		OnStartup:        app.startup,
		OnBeforeClose:    app.beforeClose,
		OnShutdown:       app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			Theme: windows.Dark,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
