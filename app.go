package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type StatusInfo struct {
	Connected    bool   `json:"connected"`
	ProfileDir   string `json:"profileDir"`
	ActiveTable  string `json:"activeTable"`
	MessageCount int    `json:"messageCount"`
	LastSync     string `json:"lastSync"`
	Error        string `json:"error"`
	Version      string `json:"version"`
	RepoURL      string `json:"repoUrl"`
}

type BootstrapData struct {
	Status   StatusInfo  `json:"status"`
	Config   AppConfig   `json:"config"`
	Messages []Message   `json:"messages"`
	Profiles []string    `json:"profiles"`
	Update   *UpdateInfo `json:"update"`
}

type App struct {
	ctx        context.Context
	mu         sync.RWMutex
	stopCh     chan struct{}
	config     AppConfig
	profileDir string
	meta       *MetadataCache
	activeTbl  string
	lastLogID  int64
	lastFP     string
	messages   []Message
	status     StatusInfo
	lastUpdate *UpdateInfo
}

func NewApp() *App {
	cfg := loadConfig()
	return &App{
		config: cfg,
		meta:   newMetadataCache(),
		status: StatusInfo{
			Version: AppVersion,
			RepoURL: fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		},
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.stopCh = make(chan struct{})

	if a.config.AlwaysOnTop {
		runtime.WindowSetAlwaysOnTop(ctx, true)
	}

	a.reloadAll()

	go a.watchLoop()
	go a.updateLoop()
}

func (a *App) shutdown(ctx context.Context) {
	if a.stopCh != nil {
		select {
		case <-a.stopCh:
		default:
			close(a.stopCh)
		}
	}
}

func (a *App) reloadAll() {
	a.mu.Lock()
	preferred := a.config.ProfileDir
	a.mu.Unlock()

	profileDir := resolveProfileDir(preferred)
	nowStr := time.Now().Format("15:04:05")

	if profileDir == "" {
		a.mu.Lock()
		a.profileDir = ""
		a.status = StatusInfo{
			Connected:  false,
			ProfileDir: "",
			LastSync:   nowStr,
			Error:      "Output Messenger profile not found in %APPDATA%\\Output Messenger",
			Version:    AppVersion,
			RepoURL:    fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		}
		a.mu.Unlock()
		return
	}

	meta, _ := loadMetadataSnapshot(profileDir)
	table, msgs, err := fetchInitialMessages(profileDir, meta, 200)

	a.mu.Lock()
	a.profileDir = profileDir
	a.meta = meta
	a.lastFP = fileFingerprint(profileDir)

	if err != nil {
		a.status = StatusInfo{
			Connected:  false,
			ProfileDir: profileDir,
			LastSync:   nowStr,
			Error:      err.Error(),
			Version:    AppVersion,
			RepoURL:    fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		}
		a.mu.Unlock()
		return
	}

	a.activeTbl = table
	a.messages = msgs
	if len(msgs) > 0 {
		a.lastLogID = msgs[len(msgs)-1].LogID
	} else {
		a.lastLogID = 0
	}
	a.status = StatusInfo{
		Connected:    true,
		ProfileDir:   profileDir,
		ActiveTable:  table,
		MessageCount: len(msgs),
		LastSync:     nowStr,
		Version:      AppVersion,
		RepoURL:      fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
	}
	statusCopy := a.status
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}
}

func (a *App) watchLoop() {
	pollTicker := time.NewTicker(1 * time.Second)
	metaTicker := time.NewTicker(60 * time.Second)
	defer pollTicker.Stop()
	defer metaTicker.Stop()

	for {
		select {
		case <-a.stopCh:
			return
		case <-metaTicker.C:
			a.mu.RLock()
			dir := a.profileDir
			a.mu.RUnlock()
			if dir != "" {
				if meta, err := loadMetadataSnapshot(dir); err == nil {
					a.mu.Lock()
					a.meta = meta
					a.mu.Unlock()
				}
			}
		case <-pollTicker.C:
			a.pollOnce()
		}
	}
}

func (a *App) pollOnce() {
	a.mu.RLock()
	dir := a.profileDir
	prevFP := a.lastFP
	table := a.activeTbl
	lastID := a.lastLogID
	meta := a.meta
	connected := a.status.Connected
	a.mu.RUnlock()

	if dir == "" || !connected {
		a.reloadAll()
		return
	}

	fp := fileFingerprint(dir)
	if fp == "" || fp == prevFP {
		return
	}

	newTable, newMsgs, err := fetchNewMessages(dir, table, lastID, meta)
	if err != nil {
		return
	}

	nowStr := time.Now().Format("15:04:05")
	a.mu.Lock()
	a.lastFP = fp
	a.activeTbl = newTable
	if len(newMsgs) > 0 {
		a.messages = append(a.messages, newMsgs...)
		if len(a.messages) > 500 {
			a.messages = a.messages[len(a.messages)-500:]
		}
		a.lastLogID = newMsgs[len(newMsgs)-1].LogID
	}
	a.status.Connected = true
	a.status.ActiveTable = newTable
	a.status.MessageCount = len(a.messages)
	a.status.LastSync = nowStr
	a.status.Error = ""
	statusCopy := a.status
	a.mu.Unlock()

	if a.ctx != nil {
		for _, m := range newMsgs {
			runtime.EventsEmit(a.ctx, "om:message", m)
		}
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}
}

func (a *App) updateLoop() {
	select {
	case <-a.stopCh:
		return
	case <-time.After(2 * time.Second):
	}

	a.checkAndEmitUpdate()

	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			a.mu.RLock()
			auto := a.config.AutoCheckUpdates
			a.mu.RUnlock()
			if auto {
				a.checkAndEmitUpdate()
			}
		}
	}
}

func (a *App) checkAndEmitUpdate() {
	info := fetchLatestReleaseInfo()
	a.mu.Lock()
	a.lastUpdate = &info
	a.mu.Unlock()

	if a.ctx != nil && info.HasUpdate {
		runtime.EventsEmit(a.ctx, "update:available", info)
	}
}

func (a *App) GetBootstrap() BootstrapData {
	a.mu.RLock()
	defer a.mu.RUnlock()

	msgs := make([]Message, len(a.messages))
	copy(msgs, a.messages)

	var upd *UpdateInfo
	if a.lastUpdate != nil {
		u := *a.lastUpdate
		upd = &u
	}

	return BootstrapData{
		Status:   a.status,
		Config:   a.config,
		Messages: msgs,
		Profiles: listProfileDirs(),
		Update:   upd,
	}
}

func (a *App) RefreshNow() BootstrapData {
	a.reloadAll()
	return a.GetBootstrap()
}

func (a *App) SaveConfig(cfg AppConfig) (AppConfig, error) {
	if cfg.FontSize < 11 || cfg.FontSize > 22 {
		cfg.FontSize = 14
	}
	if cfg.AlertTypes == nil {
		cfg.AlertTypes = []string{}
	}

	a.mu.Lock()
	profileChanged := cfg.ProfileDir != a.config.ProfileDir
	a.config = cfg
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.WindowSetAlwaysOnTop(a.ctx, cfg.AlwaysOnTop)
	}
	if err := saveConfigFile(cfg); err != nil {
		return cfg, err
	}
	if profileChanged {
		a.reloadAll()
	}
	return cfg, nil
}

func (a *App) CheckForUpdates() UpdateInfo {
	info := fetchLatestReleaseInfo()
	a.mu.Lock()
	a.lastUpdate = &info
	a.mu.Unlock()
	return info
}

func (a *App) InstallUpdate(downloadURL string) error {
	return downloadAndApplyUpdate(a.ctx, downloadURL)
}

func (a *App) OpenExternalURL(url string) {
	if a.ctx != nil && url != "" {
		runtime.BrowserOpenURL(a.ctx, url)
	}
}

func (a *App) OpenFileLocation(filePath string) error {
	if filePath == "" {
		return fmt.Errorf("empty file path")
	}
	clean := filepath.Clean(filePath)
	if _, err := os.Stat(clean); err == nil {
		return exec.Command("explorer", "/select,"+clean).Start()
	}
	dir := filepath.Dir(clean)
	if _, err := os.Stat(dir); err == nil {
		return exec.Command("explorer", dir).Start()
	}
	return fmt.Errorf("file not found on disk: %s", clean)
}

func (a *App) MinimizeWindow() {
	if a.ctx != nil {
		runtime.WindowMinimise(a.ctx)
	}
}

func (a *App) ToggleMaximizeWindow() {
	if a.ctx != nil {
		runtime.WindowToggleMaximise(a.ctx)
	}
}

func (a *App) CloseApp() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}
