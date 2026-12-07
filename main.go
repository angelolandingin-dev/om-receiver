package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

// Build-time variables overridden via -ldflags in CI releases.
var (
	AppVersion = "0.1.0"
	RepoOwner  = "angelolandingin-dev"
	RepoName   = "om-receiver"
)

func main() {
	cleanupOldBinary()

	app := NewApp()

	err := wails.Run(&options.App{
		Title:            "OM Receiver",
		Width:            1100,
		Height:           720,
		MinWidth:         760,
		MinHeight:        520,
		Frameless:        true,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 15, G: 17, B: 21, A: 255},
		OnStartup:        app.startup,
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
