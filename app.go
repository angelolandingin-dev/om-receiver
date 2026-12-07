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
	Connected    bool     `json:"connected"`
	ProfileDir   string   `json:"profileDir"`
	ActiveTable  string   `json:"activeTable"`
	MonthTables  []string `json:"monthTables"`
	MessageCount int      `json:"messageCount"`
	LastSync     string   `json:"lastSync"`
	SelfName     string   `json:"selfName"`
	Error        string   `json:"error"`
	Version      string   `json:"version"`
	RepoURL      string   `json:"repoUrl"`
}

type BootstrapData struct {
	Status         StatusInfo      `json:"status"`
	Config         AppConfig       `json:"config"`
	Messages       []Message       `json:"messages"`
	Contacts       []Contact       `json:"contacts"`
	Rooms          []Chatroom      `json:"rooms"`
	Presets        []PresetMessage `json:"presets"`
	CustomStatuses []CustomStatus  `json:"customStatuses"`
	LocalState     LocalState      `json:"localState"`
	Bridge         BridgeStatus    `json:"bridge"`
	Profiles       []string        `json:"profiles"`
	Update         *UpdateInfo     `json:"update"`
}

type App struct {
	ctx         context.Context
	mu          sync.RWMutex
	stopCh      chan struct{}
	config      AppConfig
	localState  LocalState
	profileDir  string
	meta        *MetadataCache
	activeTbl   string
	monthTables []string
	lastLogID   int64
	lastFP      string
	messages    []Message
	status      StatusInfo
	lastUpdate  *UpdateInfo
}

func NewApp() *App {
	cfg := loadConfig()
	return &App{
		config:     cfg,
		localState: loadLocalState(),
		meta:       newMetadataCache(),
		status: StatusInfo{
			Version:     AppVersion,
			MonthTables: []string{},
			RepoURL:     fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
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
	starred := a.localState.Starred
	a.mu.Unlock()

	profileDir := resolveProfileDir(preferred)
	nowStr := time.Now().Format("15:04:05")

	if profileDir == "" {
		a.mu.Lock()
		a.profileDir = ""
		a.status = StatusInfo{
			Connected:   false,
			ProfileDir:  "",
			MonthTables: []string{},
			LastSync:    nowStr,
			Error:       "Output Messenger profile not found in %APPDATA%\\Output Messenger",
			Version:     AppVersion,
			RepoURL:     fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		}
		a.mu.Unlock()
		return
	}

	meta, _ := loadMetadataSnapshot(profileDir)
	table, allTables, msgs, err := fetchInitialMessages(profileDir, meta, starred, 800)

	a.mu.Lock()
	a.profileDir = profileDir
	a.meta = meta
	a.lastFP = fileFingerprint(profileDir)

	if err != nil {
		a.status = StatusInfo{
			Connected:   false,
			ProfileDir:  profileDir,
			MonthTables: []string{},
			LastSync:    nowStr,
			Error:       err.Error(),
			Version:     AppVersion,
			RepoURL:     fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		}
		a.mu.Unlock()
		return
	}

	a.activeTbl = table
	a.monthTables = allTables
	a.messages = msgs
	a.lastLogID = 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Table == table {
			a.lastLogID = msgs[i].LogID
			break
		}
	}
	selfName := inferSelfName(msgs, meta)
	a.status = StatusInfo{
		Connected:    true,
		ProfileDir:   profileDir,
		ActiveTable:  table,
		MonthTables:  allTables,
		MessageCount: len(msgs),
		LastSync:     nowStr,
		SelfName:     selfName,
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
			a.mu.RUnlock()
			if dir != "" {
				if meta, err := loadMetadataSnapshot(dir); err == nil {
					a.mu.Lock()
					a.meta = meta
					contacts := make([]Contact, len(meta.Contacts))
					copy(contacts, meta.Contacts)
					a.mu.Unlock()
					if a.ctx != nil {
						runtime.EventsEmit(a.ctx, "om:contacts", contacts)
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
	starred := a.localState.Starred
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

	newTable, newMsgs, err := fetchNewMessages(dir, table, lastID, meta, starred)
	if err != nil {
		return
	}

	nowStr := time.Now().Format("15:04:05")
	a.mu.Lock()
	a.lastFP = fp
	a.activeTbl = newTable
	if len(newMsgs) > 0 {
		a.messages = append(a.messages, newMsgs...)
		if len(a.messages) > 2000 {
			a.messages = a.messages[len(a.messages)-2000:]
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

// --- Bound Methods Exposed to Frontend ---

func (a *App) GetBootstrap() BootstrapData {
	a.mu.RLock()
	msgs := make([]Message, len(a.messages))
	copy(msgs, a.messages)

	var contacts []Contact
	var rooms []Chatroom
	var presets []PresetMessage
	var statuses []CustomStatus
	if a.meta != nil {
		contacts = append(contacts, a.meta.Contacts...)
		rooms = append(rooms, a.meta.Rooms...)
		presets = append(presets, a.meta.Presets...)
		statuses = append(statuses, a.meta.CustomStatuses...)
	}
	presets = append(presets, a.localState.UserPresets...)

	var upd *UpdateInfo
	if a.lastUpdate != nil {
		u := *a.lastUpdate
		upd = &u
	}
	status := a.status
	cfg := a.config
	loc := a.localState
	a.mu.RUnlock()

	if contacts == nil {
		contacts = []Contact{}
	}
	if rooms == nil {
		rooms = []Chatroom{}
	}
	if presets == nil {
		presets = []PresetMessage{}
	}
	if statuses == nil {
		statuses = []CustomStatus{}
	}

	return BootstrapData{
		Status:         status,
		Config:         cfg,
		Messages:       msgs,
		Contacts:       contacts,
		Rooms:          rooms,
		Presets:        presets,
		CustomStatuses: statuses,
		LocalState:     loc,
		Bridge:         queryBridgeStatus(),
		Profiles:       listProfileDirs(),
		Update:         upd,
	}
}

func (a *App) RefreshNow() BootstrapData {
	a.reloadAll()
	return a.GetBootstrap()
}

func (a *App) LoadMonthArchive(tableName string) ([]Message, error) {
	a.mu.RLock()
	dir := a.profileDir
	meta := a.meta
	starred := a.localState.Starred
	a.mu.RUnlock()
	if dir == "" {
		return nil, fmt.Errorf("profile directory not connected")
	}
	return fetchMonthTable(dir, tableName, meta, starred)
}

func (a *App) GetBridgeStatus() BridgeStatus {
	return queryBridgeStatus()
}

func (a *App) SendMessage(targetName, message string, isRoom bool) error {
	if err := bridgeSendViaUIA(targetName, message, isRoom); err != nil {
		return err
	}
	// Trigger an immediate poll shortly after send so the new message appears quickly
	go func() {
		time.Sleep(350 * time.Millisecond)
		a.pollOnce()
	}()
	return nil
}

func (a *App) SendBuzz(targetName string, isRoom bool) error {
	return a.SendMessage(targetName, "/b", isRoom)
}

func (a *App) SendAcknowledgement(targetName, message string, isRoom bool) error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return fmt.Errorf("acknowledgement message is empty")
	}
	return a.SendMessage(targetName, "/ack "+msg, isRoom)
}

func (a *App) SetPresenceStatus(status string) error {
	status = strings.TrimSpace(status)
	if status == "" {
		return fmt.Errorf("status is empty")
	}
	// /p changes presence status in Output Messenger when sent in any open chat
	return bridgeSendViaUIA("", "/p "+status, false)
}

func (a *App) PickAndSendFile(targetName string, isRoom bool) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("window context unavailable")
	}
	filePath, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select file to send via Output Messenger",
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(filePath) == "" {
		return "", nil
	}
	if err := bridgeSendFileViaUIA(targetName, filePath, isRoom); err != nil {
		return "", err
	}
	return filepath.Base(filePath), nil
}

func (a *App) OpenInOfficialClient(targetName string) error {
	return bridgeOpenOfficialWindow(targetName)
}

func (a *App) ToggleStarMessage(key string) (bool, error) {
	a.mu.Lock()
	if a.localState.Starred == nil {
		a.localState.Starred = make(map[string]bool)
	}
	next := !a.localState.Starred[key]
	if next {
		a.localState.Starred[key] = true
	} else {
		delete(a.localState.Starred, key)
	}
	for i := range a.messages {
		sk := a.messages[i].MessageID
		if sk == "" {
			sk = fmt.Sprintf("%s:%d", a.messages[i].Table, a.messages[i].LogID)
		}
		if sk == key {
			a.messages[i].IsStarred = next
		}
	}
	st := a.localState
	a.mu.Unlock()
	return next, saveLocalState(st)
}

func (a *App) TogglePinConvo(convoKey string) ([]string, error) {
	a.mu.Lock()
	idx := -1
	for i, k := range a.localState.PinnedConv {
		if k == convoKey {
			idx = i
			break
		}
	}
	if idx >= 0 {
		a.localState.PinnedConv = append(a.localState.PinnedConv[:idx], a.localState.PinnedConv[idx+1:]...)
	} else {
		a.localState.PinnedConv = append([]string{convoKey}, a.localState.PinnedConv...)
	}
	out := append([]string{}, a.localState.PinnedConv...)
	st := a.localState
	a.mu.Unlock()
	return out, saveLocalState(st)
}

func (a *App) ToggleMuteConvo(convoKey string) ([]string, error) {
	a.mu.Lock()
	idx := -1
	for i, k := range a.localState.MutedConv {
		if k == convoKey {
			idx = i
			break
		}
	}
	if idx >= 0 {
		a.localState.MutedConv = append(a.localState.MutedConv[:idx], a.localState.MutedConv[idx+1:]...)
	} else {
		a.localState.MutedConv = append(a.localState.MutedConv, convoKey)
	}
	out := append([]string{}, a.localState.MutedConv...)
	st := a.localState
	a.mu.Unlock()
	return out, saveLocalState(st)
}

func (a *App) SaveDraft(convoKey, draft string) error {
	a.mu.Lock()
	if a.localState.Drafts == nil {
		a.localState.Drafts = make(map[string]string)
	}
	if strings.TrimSpace(draft) == "" {
		delete(a.localState.Drafts, convoKey)
	} else {
		a.localState.Drafts[convoKey] = draft
	}
	st := a.localState
	a.mu.Unlock()
	return saveLocalState(st)
}

func (a *App) SaveUserPresets(presets []PresetMessage) ([]PresetMessage, error) {
	a.mu.Lock()
	a.localState.UserPresets = presets
	st := a.localState
	a.mu.Unlock()
	return presets, saveLocalState(st)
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
