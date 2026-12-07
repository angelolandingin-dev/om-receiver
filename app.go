package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	SelfName     string `json:"selfName"`
}

type BootstrapData struct {
	Status          StatusInfo      `json:"status"`
	Config          AppConfig       `json:"config"`
	Messages        []Message       `json:"messages"`
	Contacts        []Contact       `json:"contacts"`
	Chatrooms       []Chatroom      `json:"chatrooms"`
	Presets         []PresetMessage `json:"presets"`
	Profiles        []string        `json:"profiles"`
	AvailableMonths []string        `json:"availableMonths"`
	LoadedMonths    []string        `json:"loadedMonths"`
	Update          *UpdateInfo     `json:"update"`
}

type App struct {
	ctx             context.Context
	mu              sync.RWMutex
	stopCh          chan struct{}
	config          AppConfig
	profileDir      string
	meta            *MetadataCache
	activeTbl       string
	lastLogID       int64
	lastFP          string
	monthsToLoad    int
	availableMonths []string
	loadedMonths    []string
	messages        []Message
	status          StatusInfo
	lastUpdate      *UpdateInfo
}

func NewApp() *App {
	cfg := loadConfig()
	return &App{
		config:       cfg,
		meta:         newMetadataCache(),
		monthsToLoad: 2,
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

func (a *App) applyLocalStars(msgs []Message) {
	if len(a.config.StarredKeys) == 0 {
		return
	}
	set := make(map[string]bool, len(a.config.StarredKeys))
	for _, k := range a.config.StarredKeys {
		set[k] = true
	}
	for i := range msgs {
		key := fmt.Sprintf("%s:%d", msgs[i].Table, msgs[i].LogID)
		if set[key] {
			msgs[i].IsStarred = true
		}
	}
}

func (a *App) reloadAll() {
	a.mu.Lock()
	preferred := a.config.ProfileDir
	monthCount := a.monthsToLoad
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
	allMonths, loadedMonths, msgs, err := fetchMonthsMessages(profileDir, meta, monthCount)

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

	a.applyLocalStars(msgs)

	table := ""
	if len(allMonths) > 0 {
		table = allMonths[0]
	}
	a.activeTbl = table
	a.availableMonths = allMonths
	a.loadedMonths = loadedMonths
	a.messages = msgs
	a.lastLogID = 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Table == table {
			a.lastLogID = msgs[i].LogID
			break
		}
	}
	a.status = StatusInfo{
		Connected:    true,
		ProfileDir:   profileDir,
		ActiveTable:  table,
		MessageCount: len(msgs),
		LastSync:     nowStr,
		Version:      AppVersion,
		RepoURL:      fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		SelfName:     meta.SelfName,
	}
	statusCopy := a.status
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}
}

func (a *App) watchLoop() {
	pollTicker := time.NewTicker(900 * time.Millisecond)
	metaTicker := time.NewTicker(20 * time.Second)
	defer pollTicker.Stop()
	defer metaTicker.Stop()

	for {
		select {
		case <-a.stopCh:
			return
		case <-metaTicker.C:
			a.mu.RLock()
			dir := a.profileDir
			prevSelf := ""
			if a.meta != nil {
				prevSelf = a.meta.SelfName
			}
			a.mu.RUnlock()
			if dir != "" {
				if meta, err := loadMetadataSnapshot(dir); err == nil {
					if meta.SelfName == "" {
						meta.SelfName = prevSelf
					}
					a.mu.Lock()
					if a.meta != nil {
						meta.StarredMsgIDs = a.meta.StarredMsgIDs
					}
					a.meta = meta
					contactsCopy := append([]Contact{}, meta.Contacts...)
					roomsCopy := append([]Chatroom{}, meta.Chatrooms...)
					a.mu.Unlock()
					if a.ctx != nil {
						runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
							"contacts":  contactsCopy,
							"chatrooms": roomsCopy,
						})
					}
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
		a.applyLocalStars(newMsgs)
		a.messages = append(a.messages, newMsgs...)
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

// --- Bound Methods Exposed to Frontend ---

func (a *App) GetBootstrap() BootstrapData {
	a.mu.RLock()
	defer a.mu.RUnlock()

	msgs := make([]Message, len(a.messages))
	copy(msgs, a.messages)

	contacts := []Contact{}
	chatrooms := []Chatroom{}
	presets := []PresetMessage{}
	if a.meta != nil {
		contacts = append(contacts, a.meta.Contacts...)
		chatrooms = append(chatrooms, a.meta.Chatrooms...)
		presets = append(presets, a.meta.Presets...)
	}

	var upd *UpdateInfo
	if a.lastUpdate != nil {
		u := *a.lastUpdate
		upd = &u
	}

	return BootstrapData{
		Status:          a.status,
		Config:          a.config,
		Messages:        msgs,
		Contacts:        contacts,
		Chatrooms:       chatrooms,
		Presets:         presets,
		Profiles:        listProfileDirs(),
		AvailableMonths: append([]string{}, a.availableMonths...),
		LoadedMonths:    append([]string{}, a.loadedMonths...),
		Update:          upd,
	}
}

func (a *App) RefreshNow() BootstrapData {
	a.reloadAll()
	return a.GetBootstrap()
}

func (a *App) LoadOlderMonth() BootstrapData {
	a.mu.Lock()
	if a.monthsToLoad < len(a.availableMonths) {
		a.monthsToLoad++
	}
	a.mu.Unlock()
	a.reloadAll()
	return a.GetBootstrap()
}

func (a *App) ToggleStar(table string, logID int64) ([]string, error) {
	key := fmt.Sprintf("%s:%d", table, logID)
	a.mu.Lock()
	found := -1
	for i, k := range a.config.StarredKeys {
		if k == key {
			found = i
			break
		}
	}
	starred := false
	if found >= 0 {
		a.config.StarredKeys = append(a.config.StarredKeys[:found], a.config.StarredKeys[found+1:]...)
	} else {
		a.config.StarredKeys = append(a.config.StarredKeys, key)
		starred = true
	}
	for i := range a.messages {
		if a.messages[i].Table == table && a.messages[i].LogID == logID {
			a.messages[i].IsStarred = starred
		}
	}
	cfg := a.config
	keysCopy := append([]string{}, a.config.StarredKeys...)
	a.mu.Unlock()

	return keysCopy, saveConfigFile(cfg)
}

func (a *App) SendMessage(req SendRequest) (SendResult, error) {
	res, err := sendViaOutputMessenger(req)
	if err == nil {
		go func() {
			time.Sleep(450 * time.Millisecond)
			a.pollOnce()
		}()
	}
	return res, err
}

func (a *App) ReactToMessage(req ReactRequest) (SendResult, error) {
	return reactViaOutputMessenger(req)
}

func (a *App) OpenInOutputMessenger(targetName string) (SendResult, error) {
	return sendViaOutputMessenger(SendRequest{
		TargetName: targetName,
		Mode:       "open",
	})
}

func (a *App) PickFileToSend() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("window not ready")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select file to send via Output Messenger",
	})
}

func (a *App) DiagnoseBridge() (BridgeDiagnostics, error) {
	return diagnoseOutputMessengerBridge()
}

func (a *App) SaveConfig(cfg AppConfig) (AppConfig, error) {
	cfg.Theme = normalizeTheme(cfg.Theme)
	if cfg.ChatStyle != "bubbles" && cfg.ChatStyle != "thread" {
		cfg.ChatStyle = "bubbles"
	}
	if cfg.Density != "compact" && cfg.Density != "comfortable" {
		cfg.Density = "comfortable"
	}
	if cfg.FontSize < 12 || cfg.FontSize > 18 {
		cfg.FontSize = 14
	}
	if cfg.AlertTypes == nil {
		cfg.AlertTypes = []string{}
	}
	if cfg.StarredKeys == nil {
		a.mu.RLock()
		cfg.StarredKeys = append([]string{}, a.config.StarredKeys...)
		a.mu.RUnlock()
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

func (a *App) OpenFile(filePath string) error {
	if filePath == "" {
		return fmt.Errorf("empty file path")
	}
	clean := filepath.Clean(filePath)
	if _, err := os.Stat(clean); err != nil {
		return fmt.Errorf("file not found: %s", clean)
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", clean).Start()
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

func (a *App) GetImageDataURL(filePath string) (string, error) {
	if filePath == "" {
		return "", fmt.Errorf("empty path")
	}
	clean := filepath.Clean(filePath)
	ext := strings.ToLower(filepath.Ext(clean))
	var mime string
	switch ext {
	case ".png":
		mime = "image/png"
	case ".jpg", ".jpeg":
		mime = "image/jpeg"
	case ".gif":
		mime = "image/gif"
	case ".webp":
		mime = "image/webp"
	default:
		return "", fmt.Errorf("not an image")
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() || info.Size() > 8*1024*1024 {
		return "", fmt.Errorf("image unavailable or too large")
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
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
