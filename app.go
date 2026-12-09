package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type AuthState struct {
	Authenticated bool   `json:"authenticated"`
	AutoLoggingIn bool   `json:"autoLoggingIn"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	MyJID         string `json:"myJid"`
	DisplayName   string `json:"displayName"`
	Remember      bool   `json:"remember"`
	Error         string `json:"error"`
}

type StatusInfo struct {
	Connected    bool   `json:"connected"`
	ProfileDir   string `json:"profileDir"`
	ActiveTable  string `json:"activeTable"`
	MessageCount int    `json:"messageCount"`
	LastSync     string `json:"lastSync"`
	Error        string `json:"error"`
	Version      string `json:"version"`
	RepoURL      string `json:"repoUrl"`
	SelfName        string `json:"selfName"`
	MyStatus        string `json:"myStatus"`
	PersonalMessage string `json:"personalMessage"`
	ServerAddr      string `json:"serverAddr"`
}

type BootstrapData struct {
	Auth            AuthState       `json:"auth"`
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
	auth            AuthState
	xmpp            *XMPPClient
	profileDir      string
	meta            *MetadataCache
	monthsToLoad    int
	availableMonths []string
	loadedMonths    []string
	messages        []Message
	status          StatusInfo
	lastUpdate      *UpdateInfo
	tray            *TrayManager
	quitting        bool
	wasMaximized    bool
	sentReadIDs     map[string]bool
	lastPassword      string
	reconnecting      bool
	profilesSynced    bool
	photoDlMu         sync.Mutex
	pendingPhotoUIDs  map[int64]bool
	photoDlTimer      *time.Timer
	lastNotifConvo    string
}

func (a *App) queueProfilePhotoDownload(uids ...int64) {
	a.photoDlMu.Lock()
	if a.pendingPhotoUIDs == nil {
		a.pendingPhotoUIDs = make(map[int64]bool)
	}
	added := false
	for _, id := range uids {
		if id > 0 && !a.pendingPhotoUIDs[id] {
			a.pendingPhotoUIDs[id] = true
			added = true
		}
	}
	if !added {
		a.photoDlMu.Unlock()
		return
	}
	if a.photoDlTimer != nil {
		a.photoDlTimer.Stop()
	}
	a.photoDlTimer = time.AfterFunc(450*time.Millisecond, func() {
		a.photoDlMu.Lock()
		batch := make([]int64, 0, len(a.pendingPhotoUIDs))
		for id := range a.pendingPhotoUIDs {
			batch = append(batch, id)
		}
		a.pendingPhotoUIDs = make(map[int64]bool)
		a.photoDlTimer = nil
		a.photoDlMu.Unlock()
		if len(batch) == 0 {
			return
		}
		a.mu.RLock()
		client := a.xmpp
		a.mu.RUnlock()
		if client != nil {
			_ = client.RequestDownloadProfiles(batch)
		}
	})
	a.photoDlMu.Unlock()
}

func detectLastServerHost() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		if d, err := os.UserConfigDir(); err == nil {
			appData = d
		}
	}
	logPath := filepath.Join(appData, "Output Messenger", "OutputMessenger.log")
	data, err := os.ReadFile(logPath)
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`(\d{1,3}(?:\.\d{1,3}){3}):14121`)
	matches := re.FindAllStringSubmatch(string(data), -1)
	if len(matches) > 0 {
		return matches[len(matches)-1][1]
	}
	return ""
}

func NewApp() *App {
	cleanupLegacyLocalDB()
	cfg := loadConfig()
	if cfg.ServerHost == "" {
		if detected := detectLastServerHost(); detected != "" {
			cfg.ServerHost = detected
		}
	}
	return &App{
		config:       cfg,
		meta:         newMetadataCache(),
		monthsToLoad: 2,
		sentReadIDs:  make(map[string]bool),
		auth: AuthState{
			Authenticated: false,
			Host:          cfg.ServerHost,
			Port:          cfg.ServerPort,
			Username:      cfg.Username,
			Remember:      cfg.RememberLogin,
		},
		status: StatusInfo{
			Version:  AppVersion,
			MyStatus: "Online",
			RepoURL:  fmt.Sprintf("https://github.com/%s/%s", RepoOwner, RepoName),
		},
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.stopCh = make(chan struct{})

	if a.config.AlwaysOnTop {
		runtime.WindowSetAlwaysOnTop(ctx, true)
	}

	// Load local history cache (read-only) so UI has metadata ready
	a.loadLocalHistory()

	// Start Windows system tray icon & apply dynamic theme/accent window & tray icon
	a.tray = StartTray(a.ShowWindow, a.setStatusFromTray, a.QuitApp, a.TriggerReconnect)
	themeInit, accentInit := a.config.Theme, a.config.Accent
	go func() {
		time.Sleep(450 * time.Millisecond)
		EnableTaskbarClickMinimize("Outpost")
		if a.tray != nil {
			a.tray.SetDynamicIcon("Outpost", themeInit, accentInit)
		} else {
			ApplyAppWindowIcon("Outpost")
		}
	}()

	// Attempt automatic sign-in with retry backoff if saved credentials exist
	if a.config.RememberLogin && a.config.ServerHost != "" && a.config.Username != "" && a.config.SavedPassword != "" {
		a.mu.Lock()
		a.auth.AutoLoggingIn = true
		host, port, user, pass := a.config.ServerHost, a.config.ServerPort, a.config.Username, a.config.SavedPassword
		a.mu.Unlock()
		go a.autoLoginLoop(host, port, user, pass)
	}

	go a.updateLoop()
	go a.omLogWatchLoop()
}

// omLogWatchLoop polls OMLog.db3 metadata every few seconds so files or edits written
// directly by a parallel Output Messenger instance on the same machine appear live in Outpost.
func (a *App) omLogWatchLoop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	lastSig := ""
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			a.mu.RLock()
			quitting := a.quitting
			authed := a.auth.Authenticated
			profDir := a.profileDir
			meta := a.meta
			a.mu.RUnlock()
			if quitting || !authed || profDir == "" {
				continue
			}
			dbPath := filepath.Join(profDir, "Log", "OMLog.db3")
			var dbSize, dbMod, walSize, walMod int64
			if fi, err := os.Stat(dbPath); err == nil {
				dbSize, dbMod = fi.Size(), fi.ModTime().UnixNano()
			} else {
				continue
			}
			if fi, err := os.Stat(dbPath + "-wal"); err == nil {
				walSize, walMod = fi.Size(), fi.ModTime().UnixNano()
			}
			sig := fmt.Sprintf("%d:%d:%d:%d", dbSize, dbMod, walSize, walMod)
			if sig == lastSig {
				continue
			}
			if lastSig == "" {
				lastSig = sig
				continue
			}
			lastSig = sig

			_, _, diskMsgs, err := fetchMonthsMessages(profDir, meta, 1)
			if err != nil || len(diskMsgs) == 0 {
				continue
			}

			var newMsgs []Message
			var changedAny bool

			a.mu.Lock()
			byMsgID := make(map[string]int, len(a.messages))
			byKey := make(map[string]int, len(a.messages))
			for i := range a.messages {
				if id := strings.ToLower(strings.TrimSpace(a.messages[i].MessageID)); id != "" {
					byMsgID[id] = i
				}
				byKey[fmt.Sprintf("%s:%d", a.messages[i].Table, a.messages[i].LogID)] = i
			}
			for _, dm := range diskMsgs {
				idx := -1
				if id := strings.ToLower(strings.TrimSpace(dm.MessageID)); id != "" {
					if v, ok := byMsgID[id]; ok {
						idx = v
					}
				}
				if idx == -1 {
					if v, ok := byKey[fmt.Sprintf("%s:%d", dm.Table, dm.LogID)]; ok {
						idx = v
					}
				}
				if idx == -1 {
					a.messages = append(a.messages, dm)
					newIdx := len(a.messages) - 1
					if id := strings.ToLower(strings.TrimSpace(dm.MessageID)); id != "" {
						byMsgID[id] = newIdx
					}
					byKey[fmt.Sprintf("%s:%d", dm.Table, dm.LogID)] = newIdx
					newMsgs = append(newMsgs, dm)
				} else {
					cur := &a.messages[idx]
					if cur.FileDescription == "" && dm.FileDescription != "" {
						cur.FileDescription = dm.FileDescription
						changedAny = true
					}
					if cur.SeenDate == "" && dm.SeenDate != "" {
						cur.SeenDate = dm.SeenDate
						changedAny = true
					}
					if !cur.IsDelivered && dm.IsDelivered {
						cur.IsDelivered = true
						changedAny = true
					}
					if cur.AcknowledgedUsers != dm.AcknowledgedUsers && dm.AcknowledgedUsers != "" {
						cur.AcknowledgedUsers = dm.AcknowledgedUsers
						cur.IsAcknowledged = dm.IsAcknowledged || cur.IsAcknowledged
						changedAny = true
					}
					if !cur.IsEdit && dm.IsEdit {
						cur.IsEdit = true
						cur.Message = dm.Message
						if dm.Message == "" && !dm.IsFile {
							cur.IsFile = false
							cur.FileName = ""
							cur.FilePath = ""
						}
						changedAny = true
					}
				}
			}
			if len(newMsgs) > 0 {
				a.status.MessageCount = len(a.messages)
				a.status.LastSync = time.Now().Format("15:04:05")
			}
			a.mu.Unlock()

			if a.ctx != nil {
				for _, m := range newMsgs {
					runtime.EventsEmit(a.ctx, "om:message", m)
				}
				if changedAny && len(newMsgs) == 0 {
					runtime.EventsEmit(a.ctx, "om:sync", true)
				}
			}
		}
	}
}

func isPermanentAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not-authorized") ||
		strings.Contains(msg, "invalid") ||
		strings.Contains(msg, "incorrect") ||
		strings.Contains(msg, "wrong password") ||
		strings.Contains(msg, "credentials") ||
		strings.Contains(msg, "forbidden")
}

func (a *App) autoLoginLoop(host string, port int, username, password string) {
	delays := []time.Duration{0, 2 * time.Second, 4 * time.Second, 6 * time.Second, 10 * time.Second, 15 * time.Second}
	for i, d := range delays {
		if d > 0 {
			select {
			case <-a.stopCh:
				return
			case <-time.After(d):
			}
		}
		a.mu.RLock()
		stop := a.quitting || a.auth.Authenticated || !a.config.RememberLogin || a.config.SavedPassword == ""
		a.mu.RUnlock()
		if stop {
			return
		}
		_, err := a.Login(host, port, username, password, true)
		if err == nil {
			return
		}
		if isPermanentAuthError(err) || i == len(delays)-1 {
			a.mu.Lock()
			a.auth.AutoLoggingIn = false
			authCopy := a.auth
			a.mu.Unlock()
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "om:auth", authCopy)
			}
			return
		}
		// Keep AutoLoggingIn = true during transient network retries so UI doesn't flash a dead login prompt
		a.mu.Lock()
		a.auth.AutoLoggingIn = true
		a.auth.Error = fmt.Sprintf("Connecting to %s… (retry %d/%d)", host, i+2, len(delays))
		authCopy := a.auth
		a.mu.Unlock()
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "om:auth", authCopy)
		}
	}
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.RLock()
	quitting := a.quitting
	closeToTray := a.config.CloseToTray
	a.mu.RUnlock()
	if !quitting && closeToTray {
		a.mu.Lock()
		a.wasMaximized = runtime.WindowIsMaximised(ctx)
		a.mu.Unlock()
		runtime.WindowHide(ctx)
		return true
	}
	return false
}

func (a *App) setStatusFromTray(status string) {
	_, _ = a.SendMessage(SendRequest{Mode: "status", StatusText: status})
}

func (a *App) ShowWindow() {
	if a.ctx == nil {
		return
	}
	a.mu.Lock()
	wasMax := a.wasMaximized
	tray := a.tray
	notifConvo := a.lastNotifConvo
	a.lastNotifConvo = ""
	a.mu.Unlock()
	if tray != nil {
		tray.DismissToast()
	}

	if runtime.WindowIsMinimised(a.ctx) {
		runtime.WindowUnminimise(a.ctx)
	}
	runtime.WindowShow(a.ctx)
	if wasMax && !runtime.WindowIsMaximised(a.ctx) {
		runtime.WindowMaximise(a.ctx)
	}
	BringAppWindowToFront("Outpost")
	if notifConvo != "" {
		runtime.EventsEmit(a.ctx, "om:open-convo", notifConvo)
	}
}

func (a *App) prepareForUpdateExit() {
	a.mu.Lock()
	a.quitting = true
	tray := a.tray
	a.tray = nil
	client := a.xmpp
	a.xmpp = nil
	a.mu.Unlock()
	if tray != nil {
		tray.Close()
	}
	if client != nil {
		client.Close()
	}
	ReleaseSingleInstance()
}

func (a *App) shutdown(ctx context.Context) {
	a.mu.Lock()
	client := a.xmpp
	a.xmpp = nil
	tray := a.tray
	a.tray = nil
	a.mu.Unlock()
	if tray != nil {
		tray.Close()
	}
	if client != nil {
		client.Close()
	}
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

func (a *App) loadLocalHistory() {
	a.mu.RLock()
	preferred := a.config.ProfileDir
	username := a.auth.Username
	if username == "" {
		username = a.config.Username
	}
	monthCount := a.monthsToLoad
	a.mu.RUnlock()

	profileDir := ensureOMProfileDir(preferred, username)
	var meta *MetadataCache
	var allMonths, loadedMonths []string
	var msgs []Message
	if profileDir != "" {
		meta, _ = loadMetadataSnapshot(profileDir)
		allMonths, loadedMonths, msgs, _ = fetchMonthsMessages(profileDir, meta, monthCount)
	}
	if meta == nil {
		meta = newMetadataCache()
	}

	a.mu.Lock()
	a.profileDir = profileDir
	a.meta = meta
	a.applyLocalStars(msgs)
	a.availableMonths = allMonths
	a.loadedMonths = loadedMonths
	a.messages = msgs
	if meta.SelfName != "" {
		a.status.SelfName = meta.SelfName
		if a.auth.DisplayName == "" {
			a.auth.DisplayName = meta.SelfName
		}
	}
	a.status.ProfileDir = profileDir
	if len(allMonths) > 0 {
		a.status.ActiveTable = allMonths[0]
	}
	a.status.MessageCount = len(msgs)
	a.mu.Unlock()
}

func (a *App) Login(host string, port int, username, password string, remember bool) (BootstrapData, error) {
	host = strings.TrimSpace(host)
	username = strings.TrimSpace(username)
	if port <= 0 {
		port = 14121
	}

	// Close any existing XMPP session first
	a.mu.Lock()
	old := a.xmpp
	a.xmpp = nil
	prevUsername := a.config.Username
	if prevUsername == "" {
		prevUsername = a.auth.Username
	}
	preferredProfileDir := a.config.ProfileDir
	initDisplayName := username
	if a.meta != nil && a.meta.SelfName != "" && strings.EqualFold(prevUsername, username) {
		initDisplayName = a.meta.SelfName
	}
	initProfileDir := a.profileDir
	a.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if initProfileDir == "" || !strings.EqualFold(prevUsername, username) {
		if resolved := ensureOMProfileDir(preferredProfileDir, username); resolved != "" {
			initProfileDir = resolved
		}
	}

	client, err := DialAndLoginXMPP(XMPPCredentials{
		Host:       host,
		Port:       port,
		Username:   username,
		Password:   password,
		SelfName:   initDisplayName,
		ProfileDir: initProfileDir,
	}, XMPPCallbacks{
		OnRoster:       a.handleXMPPRoster,
		OnMessage:      a.handleXMPPMessage,
		OnReaction:     a.handleXMPPReaction,
		OnAck:          a.handleXMPPAck,
		OnReplace:      a.handleXMPPReplace,
		OnPresence:         a.handleXMPPPresence,
		OnPresenceSnapshot: a.handleXMPPPresenceSnapshot,
		OnTyping:       a.handleXMPPTyping,
		OnReceipt:      a.handleXMPPReceipt,
		OnProfileZip:   a.handleProfileZip,
		OnDisconnected: a.handleXMPPDisconnect,
	})
	if err != nil {
		a.mu.Lock()
		a.auth = AuthState{
			Authenticated: false,
			Host:          host,
			Port:          port,
			Username:      username,
			Remember:      remember,
			Error:         err.Error(),
		}
		a.status.Connected = false
		a.status.Error = err.Error()
		authCopy := a.auth
		statusCopy := a.status
		a.mu.Unlock()
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "om:auth", authCopy)
			runtime.EventsEmit(a.ctx, "om:status", statusCopy)
		}
		return a.GetBootstrap(), err
	}

	nowStr := time.Now().Format("15:04:05")
	a.mu.Lock()
	a.xmpp = client
	a.lastPassword = password
	a.reconnecting = false
	a.profilesSynced = false
	a.config.ServerHost = host
	a.config.ServerPort = port
	a.config.Username = username
	a.config.RememberLogin = remember
	if remember {
		a.config.SavedPassword = password
	} else {
		a.config.SavedPassword = ""
	}
	displayName := initDisplayName
	if a.meta != nil && a.meta.SelfName != "" {
		displayName = a.meta.SelfName
	}

	a.auth = AuthState{
		Authenticated: true,
		AutoLoggingIn: false,
		Host:          host,
		Port:          port,
		Username:      username,
		MyJID:         client.myJID,
		DisplayName:   displayName,
		Remember:      remember,
	}
	a.status.Connected = true
	a.status.Error = ""
	a.status.LastSync = nowStr
	a.status.SelfName = displayName
	if a.status.MyStatus == "" {
		a.status.MyStatus = "Online"
	}
	a.status.PersonalMessage = a.config.PersonalMessage
	a.status.ServerAddr = fmt.Sprintf("%s:%d", host, port)
	needHistoryReload := len(a.messages) == 0 || a.profileDir == "" || !strings.EqualFold(prevUsername, username)
	monthCount := a.monthsToLoad
	cfgCopy := a.config
	authCopy := a.auth
	statusCopy := a.status
	a.mu.Unlock()

	if needHistoryReload {
		profileDir := initProfileDir
		if profileDir == "" {
			profileDir = ensureOMProfileDir(cfgCopy.ProfileDir, username)
		}
		var diskMeta *MetadataCache
		var allMonths, loadedMonths []string
		var diskMsgs []Message
		if profileDir != "" {
			diskMeta, _ = loadMetadataSnapshot(profileDir)
			allMonths, loadedMonths, diskMsgs, _ = fetchMonthsMessages(profileDir, diskMeta, monthCount)
		}
		if diskMeta == nil {
			diskMeta = newMetadataCache()
		}

		a.mu.Lock()
		a.profileDir = profileDir
		a.status.ProfileDir = profileDir
		if a.meta == nil || len(a.meta.Contacts) == 0 || !strings.EqualFold(prevUsername, username) {
			// Preserve any live presence/roster entries already delivered during DialAndLoginXMPP
			if a.meta != nil && strings.EqualFold(prevUsername, username) {
				for i := range diskMeta.Contacts {
					c := &diskMeta.Contacts[i]
					if live, ok := a.meta.UsersByServerID[c.ServerUserID]; ok && c.ServerUserID > 0 {
						if live.Status != "" && live.Status != "Offline" {
							c.Status = live.Status
						}
						if live.PersonalMessage != "" {
							c.PersonalMessage = live.PersonalMessage
						}
						if live.PhotoKey != "" {
							c.PhotoKey = live.PhotoKey
						}
						if live.AvatarURL != "" {
							c.AvatarURL = live.AvatarURL
						}
						diskMeta.UsersByServerID[c.ServerUserID] = *c
						if c.DisplayName != "" {
							diskMeta.UsersByName[strings.ToLower(c.DisplayName)] = *c
						}
					}
				}
			}
			a.meta = diskMeta
		} else {
			if len(a.meta.Presets) == 0 && len(diskMeta.Presets) > 0 {
				a.meta.Presets = diskMeta.Presets
			}
			if a.meta.SelfName == "" && diskMeta.SelfName != "" {
				a.meta.SelfName = diskMeta.SelfName
			}
			if len(diskMeta.StarredMsgIDs) > 0 {
				if a.meta.StarredMsgIDs == nil {
					a.meta.StarredMsgIDs = make(map[string]bool)
				}
				for k, v := range diskMeta.StarredMsgIDs {
					if v {
						a.meta.StarredMsgIDs[k] = true
					}
				}
			}
		}

		a.applyLocalStars(diskMsgs)
		if len(a.messages) > 0 {
			seenMsgID := make(map[string]bool, len(diskMsgs))
			seenKey := make(map[string]bool, len(diskMsgs))
			for _, m := range diskMsgs {
				if m.MessageID != "" {
					seenMsgID[m.MessageID] = true
				}
				seenKey[fmt.Sprintf("%s:%d", m.Table, m.LogID)] = true
			}
			for _, m := range a.messages {
				if m.MessageID != "" && seenMsgID[m.MessageID] {
					continue
				}
				k := fmt.Sprintf("%s:%d", m.Table, m.LogID)
				if seenKey[k] {
					continue
				}
				diskMsgs = append(diskMsgs, m)
			}
		}
		a.availableMonths = allMonths
		a.loadedMonths = loadedMonths
		a.messages = diskMsgs
		if diskMeta.SelfName != "" {
			a.status.SelfName = diskMeta.SelfName
			if a.auth.DisplayName == "" || strings.EqualFold(a.auth.DisplayName, username) {
				a.auth.DisplayName = diskMeta.SelfName
			}
		}
		if len(allMonths) > 0 {
			a.status.ActiveTable = allMonths[0]
		}
		a.status.MessageCount = len(diskMsgs)
		authCopy = a.auth
		statusCopy = a.status
		a.mu.Unlock()
	}

	_ = saveConfigFile(cfgCopy)
	if strings.TrimSpace(cfgCopy.PersonalMessage) != "" {
		presType, show := presenceArgsForStatus(statusCopy.MyStatus)
		_ = client.SendPresence(presType, show, strings.TrimSpace(cfgCopy.PersonalMessage))
	}

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:auth", authCopy)
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}

	// Request missed message backlog from server once roster settles
	go func() {
		time.Sleep(1500 * time.Millisecond)
		_ = a.SyncBacklog(3)
	}()

	return a.GetBootstrap(), nil
}

func (a *App) Logout() BootstrapData {
	a.mu.Lock()
	client := a.xmpp
	a.xmpp = nil
	a.lastPassword = ""
	a.reconnecting = false
	a.profilesSynced = false
	a.config.SavedPassword = ""
	a.config.RememberLogin = false
	a.auth.Authenticated = false
	a.auth.MyJID = ""
	a.auth.Error = ""
	a.status.Connected = false
	a.status.Error = ""
	a.status.SelfName = ""
	a.messages = nil
	a.sentReadIDs = make(map[string]bool)
	cfgCopy := a.config
	authCopy := a.auth
	statusCopy := a.status
	a.mu.Unlock()

	if client != nil {
		client.Close()
	}
	_ = saveConfigFile(cfgCopy)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:auth", authCopy)
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}
	return a.GetBootstrap()
}

func (a *App) handleXMPPRoster(items []Contact) {
	a.mu.Lock()
	if a.meta == nil {
		a.meta = newMetadataCache()
	}
	var missingPhotoUIDs []int64
	for i := range items {
		c := items[i]
		if existing, ok := a.meta.UsersByServerID[c.ServerUserID]; ok && c.ServerUserID > 0 {
			if c.DisplayName == "" {
				c.DisplayName = existing.DisplayName
			}
			if c.GroupName == "" {
				c.GroupName = existing.GroupName
			}
			if c.Email == "" {
				c.Email = existing.Email
			}
			if c.Phone == "" {
				c.Phone = existing.Phone
			}
			if c.PersonalMessage == "" {
				c.PersonalMessage = existing.PersonalMessage
			}
			if c.Status == "" {
				c.Status = existing.Status
			} else {
				c.Status = normalizeDBStatus(c.Status)
			}
			if c.PhotoKey == "" {
				c.PhotoKey = existing.PhotoKey
			}
			if c.AvatarURL == "" && (c.PhotoKey == "" || c.PhotoKey == existing.PhotoKey) {
				c.AvatarURL = existing.AvatarURL
			}
		}
		if c.ServerUserID > 0 {
			key := strings.TrimSpace(c.PhotoKey)
			if key != "" {
				a.meta.PhotoKeysByServerID[c.ServerUserID] = key
			} else {
				key = a.meta.PhotoKeysByServerID[c.ServerUserID]
				c.PhotoKey = key
			}
			if key != "" {
				if av := loadAvatarDataURL(key, c.ServerUserID); av != "" {
					c.AvatarURL = av
				} else {
					missingPhotoUIDs = append(missingPhotoUIDs, c.ServerUserID)
				}
			}
		}
		items[i] = c
		if c.ServerUserID > 0 {
			a.meta.UsersByServerID[c.ServerUserID] = c
		}
		if c.DisplayName != "" {
			a.meta.UsersByName[strings.ToLower(c.DisplayName)] = c
		}
	}
	// Rebuild Contacts slice cleanly
	seen := make(map[string]bool)
	merged := make([]Contact, 0, len(a.meta.Contacts)+len(items))
	for _, c := range items {
		k := strings.ToLower(c.DisplayName)
		if k != "" && !seen[k] {
			seen[k] = true
			merged = append(merged, c)
		}
	}
	for _, c := range a.meta.Contacts {
		k := strings.ToLower(c.DisplayName)
		if k != "" && !seen[k] {
			seen[k] = true
			merged = append(merged, c)
		}
	}
	a.meta.Contacts = merged
	// Ensure self contact exists (even on machines without Output Messenger OM.db3) and sync personal message
	statusChanged := false
	myBare := bareJID(a.auth.MyJID)
	selfName := strings.TrimSpace(a.status.SelfName)
	if selfName == "" {
		selfName = strings.TrimSpace(a.auth.DisplayName)
	}
	selfLower := strings.ToLower(selfName)
	foundSelf := false
	for i := range merged {
		c := &merged[i]
		if (myBare != "" && strings.EqualFold(bareJID(c.UserKey), myBare)) ||
			(selfLower != "" && strings.EqualFold(strings.TrimSpace(c.DisplayName), selfLower)) {
			foundSelf = true
			if strings.TrimSpace(a.status.PersonalMessage) == "" {
				if pm := strings.TrimSpace(c.PersonalMessage); pm != "" {
					a.status.PersonalMessage = pm
					statusChanged = true
				}
			}
			break
		}
	}
	if !foundSelf && myBare != "" {
		myUID, _ := strconv.ParseInt(jidLocalPart(myBare), 10, 64)
		if selfName == "" {
			selfName = a.auth.Username
		}
		pk := a.meta.PhotoKeysByServerID[myUID]
		selfC := Contact{
			UserID:          myUID,
			ServerUserID:    myUID,
			UserKey:         myBare,
			DisplayName:     selfName,
			PersonalMessage: a.status.PersonalMessage,
			Status:          a.status.MyStatus,
			PhotoKey:        pk,
			AvatarURL:       loadAvatarDataURL(pk, myUID),
			IsActive:        true,
		}
		merged = append(merged, selfC)
		if myUID > 0 {
			a.meta.UsersByServerID[myUID] = selfC
		}
		if selfName != "" {
			a.meta.UsersByName[strings.ToLower(selfName)] = selfC
		}
	}
	a.meta.Contacts = merged
	a.profilesSynced = true
	statusCopy := a.status
	contactsCopy := append([]Contact{}, a.meta.Contacts...)
	roomsCopy := append([]Chatroom{}, a.meta.Chatrooms...)
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
			"contacts":  contactsCopy,
			"chatrooms": roomsCopy,
		})
		if statusChanged {
			runtime.EventsEmit(a.ctx, "om:status", statusCopy)
		}
	}
	if len(missingPhotoUIDs) > 0 {
		a.queueProfilePhotoDownload(missingPhotoUIDs...)
	}
}

func (a *App) handleXMPPMessage(msg Message) {
	a.mu.Lock()
	if a.meta != nil {
		if !msg.IsChatroom {
			if c, ok := a.meta.UsersByServerID[msg.UserID]; ok && c.DisplayName != "" {
				if !msg.IsOutgoing {
					msg.From = c.DisplayName
				} else {
					msg.To = c.DisplayName
				}
				msg.PeerName = c.DisplayName
				msg.PeerGroup = c.GroupName
				msg.PeerStatus = c.Status
				if msg.ChatKey == "" {
					msg.ChatKey = c.UserKey
				}
			}
		}
		resolveMessageIdentity(&msg, a.meta, a.status.SelfName)
	}
	// Deduplicate by MessageID; if an attachment/caption arrives for an existing ID, merge it instead of dropping
	if id := strings.TrimSpace(msg.MessageID); id != "" {
		for i := len(a.messages) - 1; i >= 0; i-- {
			if a.messages[i].MessageID == id {
				cur := &a.messages[i]
				updated := false
				if msg.IsFile && !cur.IsFile {
					cur.IsFile = true
					updated = true
				}
				if msg.FileName != "" && cur.FileName == "" {
					cur.FileName = msg.FileName
					updated = true
				}
				if msg.FilePath != "" && cur.FilePath == "" {
					cur.FilePath = msg.FilePath
					updated = true
				}
				if msg.FileSize != "" && cur.FileSize == "" {
					cur.FileSize = msg.FileSize
					updated = true
				}
				if msg.FileMode != "" && cur.FileMode == "" {
					cur.FileMode = msg.FileMode
					updated = true
				}
				if msg.FileDescription != "" && cur.FileDescription == "" {
					cur.FileDescription = msg.FileDescription
					updated = true
				}
				if msg.IsAcknowledgement && !cur.IsAcknowledgement {
					cur.IsAcknowledgement = true
					updated = true
				}
				if !updated {
					a.mu.Unlock()
					return
				}
				mergedMsg := *cur
				profDir := a.profileDir
				username := a.auth.Username
				a.mu.Unlock()
				go upsertOMLogMessage(profDir, username, mergedMsg)
				if a.ctx != nil {
					runtime.EventsEmit(a.ctx, "om:message", mergedMsg)
				}
				return
			}
		}
	}
	a.messages = append(a.messages, msg)
	a.status.MessageCount = len(a.messages)
	a.status.LastSync = time.Now().Format("15:04:05")
	statusCopy := a.status
	profDir := a.profileDir
	username := a.auth.Username
	a.mu.Unlock()

	go upsertOMLogMessage(profDir, username, msg)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:message", msg)
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}
}

func (a *App) handleXMPPReaction(ev XMPPReactionEvent) {
	a.mu.Lock()
	reactor := jidLocalPart(ev.FromJID)
	if a.meta != nil {
		for _, c := range a.meta.Contacts {
			if strings.EqualFold(c.UserKey, bareJID(ev.FromJID)) || fmt.Sprintf("%d", c.ServerUserID) == reactor {
				reactor = c.DisplayName
				break
			}
		}
	}
	nowTS := time.Now().Format("2006-01-02 15:04:05")
	for i := len(a.messages) - 1; i >= 0; i-- {
		if a.messages[i].MessageID == ev.MessageID {
			entries := strings.Split(a.messages[i].ReactedUsers, ";")
			kept := make([]string, 0, len(entries)+1)
			for _, e := range entries {
				e = strings.TrimSpace(e)
				if e == "" {
					continue
				}
				parts := strings.Split(e, "||")
				if len(parts) >= 2 && strings.EqualFold(strings.TrimSpace(parts[0]), reactor) {
					continue
				}
				kept = append(kept, e)
			}
			if ev.Emoji != "" {
				kept = append(kept, fmt.Sprintf("%s||%s||%s", reactor, ev.Emoji, nowTS))
			}
			a.messages[i].ReactedUsers = strings.Join(kept, ";")
			profDir := a.profileDir
			username := a.auth.Username
			tbl := a.messages[i].Table
			reacted := a.messages[i].ReactedUsers
			go updateOMLogReaction(profDir, username, tbl, ev.MessageID, reacted)
			break
		}
	}
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:reaction", map[string]any{
			"messageId": ev.MessageID,
			"reactor":   reactor,
			"emoji":     ev.Emoji,
		})
	}
}

func appendAckUser(existing, actor, ts string) string {
	entries := strings.Split(existing, ";")
	kept := make([]string, 0, len(entries)+1)
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		parts := strings.Split(e, "||")
		if len(parts) >= 1 && strings.EqualFold(strings.TrimSpace(parts[0]), actor) {
			continue
		}
		kept = append(kept, e)
	}
	kept = append(kept, fmt.Sprintf("%s||%s", actor, ts))
	return strings.Join(kept, ";")
}

func (a *App) handleXMPPAck(ev XMPPAckEvent) {
	a.mu.Lock()
	actor := jidLocalPart(ev.FromJID)
	if ev.IsRoom && strings.Contains(ev.FromJID, "/") {
		if res := strings.TrimSpace(strings.SplitN(ev.FromJID, "/", 2)[1]); res != "" {
			actor = res
		}
	}
	if a.meta != nil {
		for _, c := range a.meta.Contacts {
			if strings.EqualFold(c.UserKey, bareJID(ev.FromJID)) || fmt.Sprintf("%d", c.ServerUserID) == actor {
				actor = c.DisplayName
				break
			}
		}
	}
	nowTS := time.Now().Format("2006-01-02 15:04:05")
	var updatedUsers string
	for i := len(a.messages) - 1; i >= 0; i-- {
		if a.messages[i].MessageID == ev.MessageID {
			a.messages[i].IsAcknowledged = true
			a.messages[i].AcknowledgedUsers = appendAckUser(a.messages[i].AcknowledgedUsers, actor, nowTS)
			updatedUsers = a.messages[i].AcknowledgedUsers
			profDir := a.profileDir
			username := a.auth.Username
			tbl := a.messages[i].Table
			go updateOMLogAck(profDir, username, tbl, ev.MessageID, updatedUsers)
			break
		}
	}
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:ack", map[string]any{
			"messageId":         ev.MessageID,
			"actor":             actor,
			"acknowledgedUsers": updatedUsers,
		})
	}
}

func (a *App) AcknowledgeMessage(req AckRequest) (SendResult, error) {
	a.mu.RLock()
	client := a.xmpp
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}
	toJID := strings.TrimSpace(req.ChatKey)
	if toJID == "" {
		return SendResult{OK: false, Detail: "Unknown chat JID"}, fmt.Errorf("unknown chat JID")
	}
	if !strings.Contains(toJID, "@") {
		toJID += "@a"
	}
	tbl := strings.TrimSpace(req.Table)
	if tbl == "" {
		tbl = "M" + time.Now().Format("200601")
	}
	if err := client.SendAck(toJID, req.MessageID, tbl, req.IsRoom); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}

	a.mu.Lock()
	actor := a.auth.DisplayName
	if actor == "" {
		actor = a.status.SelfName
	}
	if actor == "" {
		actor = a.auth.Username
	}
	nowTS := time.Now().Format("2006-01-02 15:04:05")
	var updatedUsers string
	for i := len(a.messages) - 1; i >= 0; i-- {
		if a.messages[i].MessageID == req.MessageID {
			a.messages[i].IsAcknowledged = true
			a.messages[i].AcknowledgedUsers = appendAckUser(a.messages[i].AcknowledgedUsers, actor, nowTS)
			updatedUsers = a.messages[i].AcknowledgedUsers
			profDir := a.profileDir
			username := a.auth.Username
			msgTbl := a.messages[i].Table
			go updateOMLogAck(profDir, username, msgTbl, req.MessageID, updatedUsers)
			break
		}
	}
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:ack", map[string]any{
			"messageId":         req.MessageID,
			"actor":             actor,
			"acknowledgedUsers": updatedUsers,
		})
	}
	return SendResult{OK: true, Detail: "Acknowledged", Method: "xmpp"}, nil
}

func (a *App) handleXMPPReplace(ev XMPPReplaceEvent) {
	msgID := strings.TrimSpace(ev.MessageID)
	if msgID == "" {
		return
	}
	a.mu.Lock()
	profDir := a.profileDir
	username := a.auth.Username
	tbl := ev.Table
	for i := len(a.messages) - 1; i >= 0; i-- {
		if strings.EqualFold(a.messages[i].MessageID, msgID) {
			a.messages[i].IsEdit = true
			if ev.IsDelete {
				a.messages[i].Message = ""
				a.messages[i].IsFile = false
				a.messages[i].FileName = ""
				a.messages[i].FilePath = ""
				a.messages[i].FileSize = ""
				a.messages[i].FileMode = ""
				a.messages[i].FileDescription = ""
				a.messages[i].IsBuzz = false
				a.messages[i].IsStarred = false
			} else {
				a.messages[i].Message = ev.NewBody
			}
			if a.messages[i].Table != "" {
				tbl = a.messages[i].Table
			}
			break
		}
	}
	a.mu.Unlock()

	go updateOMLogReplace(profDir, username, tbl, msgID, ev.NewBody, ev.IsDelete)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:replace", map[string]any{
			"messageId": msgID,
			"newBody":   ev.NewBody,
			"isDelete":  ev.IsDelete,
		})
	}
}

func (a *App) DeleteMessage(req DeleteRequest) (SendResult, error) {
	a.mu.RLock()
	client := a.xmpp
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}
	msgID := strings.TrimSpace(req.MessageID)
	if msgID == "" {
		return SendResult{OK: false, Detail: "Missing message ID"}, fmt.Errorf("missing message ID")
	}
	toJID := strings.TrimSpace(req.ChatKey)
	if toJID == "" {
		return SendResult{OK: false, Detail: "Unknown chat JID"}, fmt.Errorf("unknown chat JID")
	}
	if !strings.Contains(toJID, "@") {
		toJID += "@a"
	}
	tbl := strings.TrimSpace(req.Table)
	if tbl == "" {
		tbl = "M" + time.Now().Format("200601")
	}
	if err := client.SendDeleteMessage(toJID, msgID, tbl, req.IsRoom, req.IsFile); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}

	a.mu.Lock()
	profDir := a.profileDir
	username := a.auth.Username
	for i := len(a.messages) - 1; i >= 0; i-- {
		if strings.EqualFold(a.messages[i].MessageID, msgID) {
			a.messages[i].IsEdit = true
			a.messages[i].Message = ""
			a.messages[i].IsFile = false
			a.messages[i].FileName = ""
			a.messages[i].FilePath = ""
			a.messages[i].FileSize = ""
			a.messages[i].FileMode = ""
			a.messages[i].FileDescription = ""
			a.messages[i].IsBuzz = false
			a.messages[i].IsStarred = false
			if a.messages[i].Table != "" {
				tbl = a.messages[i].Table
			}
			break
		}
	}
	a.mu.Unlock()

	go updateOMLogReplace(profDir, username, tbl, msgID, "", true)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:replace", map[string]any{
			"messageId": msgID,
			"newBody":   "",
			"isDelete":  true,
		})
	}
	return SendResult{OK: true, Detail: "Message removed", Method: "xmpp"}, nil
}

func (a *App) EditMessage(req EditRequest) (SendResult, error) {
	a.mu.RLock()
	client := a.xmpp
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}
	msgID := strings.TrimSpace(req.MessageID)
	if msgID == "" {
		return SendResult{OK: false, Detail: "Missing message ID"}, fmt.Errorf("missing message ID")
	}
	newBody := strings.TrimSpace(req.NewBody)
	if newBody == "" {
		return SendResult{OK: false, Detail: "Message cannot be empty"}, fmt.Errorf("message cannot be empty")
	}
	toJID := strings.TrimSpace(req.ChatKey)
	if toJID == "" {
		return SendResult{OK: false, Detail: "Unknown chat JID"}, fmt.Errorf("unknown chat JID")
	}
	if !strings.Contains(toJID, "@") {
		toJID += "@a"
	}
	tbl := strings.TrimSpace(req.Table)
	if tbl == "" {
		tbl = "M" + time.Now().Format("200601")
	}
	if err := client.SendEditMessage(toJID, msgID, newBody, tbl, req.IsRoom); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}

	a.mu.Lock()
	profDir := a.profileDir
	username := a.auth.Username
	for i := len(a.messages) - 1; i >= 0; i-- {
		if strings.EqualFold(a.messages[i].MessageID, msgID) {
			a.messages[i].IsEdit = true
			a.messages[i].Message = newBody
			if a.messages[i].Table != "" {
				tbl = a.messages[i].Table
			}
			break
		}
	}
	a.mu.Unlock()

	go updateOMLogReplace(profDir, username, tbl, msgID, newBody, false)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:replace", map[string]any{
			"messageId": msgID,
			"newBody":   newBody,
			"isDelete":  false,
		})
	}
	return SendResult{OK: true, Detail: "Message edited", Method: "xmpp"}, nil
}

func (a *App) handleXMPPPresenceSnapshot(events []XMPPPresenceEvent) {
	byBare := make(map[string]XMPPPresenceEvent, len(events))
	byUID := make(map[int64]XMPPPresenceEvent, len(events))
	for _, ev := range events {
		b := strings.ToLower(bareJID(ev.FromJID))
		if b == "" {
			continue
		}
		byBare[b] = ev
		if uid, err := strconv.ParseInt(jidLocalPart(b), 10, 64); err == nil && uid > 0 {
			byUID[uid] = ev
		}
	}

	a.mu.Lock()
	var missingUIDs []int64
	var contactsCopy []Contact
	var roomsCopy []Chatroom
	selfStatusChanged := false
	myBare := strings.ToLower(bareJID(a.auth.MyJID))
	if ev, ok := byBare[myBare]; ok && myBare != "" {
		if ev.Status != "" && a.status.MyStatus != ev.Status {
			a.status.MyStatus = ev.Status
			selfStatusChanged = true
		}
		if ev.StatusText != "" && a.status.PersonalMessage != ev.StatusText {
			a.status.PersonalMessage = ev.StatusText
			selfStatusChanged = true
		}
	}
	if a.meta != nil {
		for i := range a.meta.Contacts {
			c := &a.meta.Contacts[i]
			cBare := strings.ToLower(bareJID(c.UserKey))
			ev, online := byBare[cBare]
			if !online && c.ServerUserID > 0 {
				ev, online = byUID[c.ServerUserID]
			}
			if online {
				c.Status = ev.Status
				if ev.StatusText != "" {
					c.PersonalMessage = ev.StatusText
				}
				if pk := strings.TrimSpace(ev.PhotoKey); pk != "" {
					if c.ServerUserID > 0 {
						a.meta.PhotoKeysByServerID[c.ServerUserID] = pk
					}
					if c.PhotoKey != pk || c.AvatarURL == "" {
						c.PhotoKey = pk
						if av := loadAvatarDataURL(pk, c.ServerUserID); av != "" {
							c.AvatarURL = av
						} else if c.ServerUserID > 0 {
							missingUIDs = append(missingUIDs, c.ServerUserID)
						}
					}
				}
			} else {
				// cmd='46' is the authoritative list of all currently online users; everyone else is Offline
				c.Status = "Offline"
			}
			if c.ServerUserID > 0 {
				a.meta.UsersByServerID[c.ServerUserID] = *c
			}
			if c.DisplayName != "" {
				a.meta.UsersByName[strings.ToLower(c.DisplayName)] = *c
			}
		}
		for uid, ev := range byUID {
			if pk := strings.TrimSpace(ev.PhotoKey); pk != "" {
				a.meta.PhotoKeysByServerID[uid] = pk
				if !profilePhotoFileExists(pk) {
					missingUIDs = append(missingUIDs, uid)
				}
			}
		}
		contactsCopy = append([]Contact{}, a.meta.Contacts...)
		roomsCopy = append([]Chatroom{}, a.meta.Chatrooms...)
	}
	statusCopy := a.status
	a.mu.Unlock()

	if a.ctx != nil {
		if len(contactsCopy) > 0 {
			runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
				"contacts":  contactsCopy,
				"chatrooms": roomsCopy,
			})
		}
		if selfStatusChanged {
			runtime.EventsEmit(a.ctx, "om:status", statusCopy)
		}
	}
	if len(missingUIDs) > 0 {
		a.queueProfilePhotoDownload(missingUIDs...)
	}
}

func (a *App) handleXMPPPresence(ev XMPPPresenceEvent) {
	a.mu.Lock()
	changed := false
	var downloadUID int64
	evBare := bareJID(ev.FromJID)
	evUID, _ := strconv.ParseInt(jidLocalPart(evBare), 10, 64)
	pk := strings.TrimSpace(ev.PhotoKey)
	if a.meta != nil {
		matched := false
		for i := range a.meta.Contacts {
			c := &a.meta.Contacts[i]
			if strings.EqualFold(bareJID(c.UserKey), evBare) ||
				(evUID > 0 && c.ServerUserID == evUID) ||
				fmt.Sprintf("%d@a", c.ServerUserID) == strings.ToLower(evBare) {
				matched = true
				c.Status = ev.Status
				if ev.StatusText != "" || pk == "" {
					c.PersonalMessage = ev.StatusText
				}
				if pk != "" {
					uid := c.ServerUserID
					if uid == 0 {
						uid = evUID
					}
					if uid > 0 {
						a.meta.PhotoKeysByServerID[uid] = pk
					}
					if c.PhotoKey != pk || c.AvatarURL == "" {
						c.PhotoKey = pk
						if av := loadAvatarDataURL(pk, uid); av != "" {
							c.AvatarURL = av
						} else if uid > 0 {
							downloadUID = uid
						}
					}
				}
				if c.ServerUserID > 0 {
					a.meta.UsersByServerID[c.ServerUserID] = *c
				}
				if c.DisplayName != "" {
					a.meta.UsersByName[strings.ToLower(c.DisplayName)] = *c
				}
				changed = true
			}
		}
		if !matched && pk != "" && evUID > 0 {
			a.meta.PhotoKeysByServerID[evUID] = pk
			if !profilePhotoFileExists(pk) {
				downloadUID = evUID
			}
		}
	}
	var contactsCopy []Contact
	var roomsCopy []Chatroom
	selfStatusChanged := false
	myBare := bareJID(a.auth.MyJID)
	if myBare != "" && strings.EqualFold(evBare, myBare) && ev.Status != "" {
		if a.status.MyStatus != ev.Status {
			a.status.MyStatus = ev.Status
			selfStatusChanged = true
		}
		if ev.StatusText != "" && a.status.PersonalMessage != ev.StatusText {
			a.status.PersonalMessage = ev.StatusText
			selfStatusChanged = true
		}
	}
	statusCopy := a.status
	if changed && a.meta != nil {
		contactsCopy = append([]Contact{}, a.meta.Contacts...)
		roomsCopy = append([]Chatroom{}, a.meta.Chatrooms...)
	}
	a.mu.Unlock()

	if a.ctx != nil {
		if changed {
			runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
				"contacts":  contactsCopy,
				"chatrooms": roomsCopy,
			})
		}
		if selfStatusChanged {
			runtime.EventsEmit(a.ctx, "om:status", statusCopy)
		}
	}
	if downloadUID > 0 {
		a.queueProfilePhotoDownload(downloadUID)
	}
}

func (a *App) handleXMPPTyping(ev XMPPTypingEvent) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:typing", map[string]any{
			"fromJid": ev.FromJID,
			"isRoom":  ev.IsRoom,
			"typing":  ev.Typing,
		})
	}
}

func (a *App) handleXMPPReceipt(ev XMPPReceiptEvent) {
	evID := strings.TrimSpace(ev.MessageID)
	if evID == "" {
		return
	}
	a.mu.Lock()
	for i := len(a.messages) - 1; i >= 0; i-- {
		if strings.EqualFold(strings.TrimSpace(a.messages[i].MessageID), evID) {
			if ev.Delivered {
				a.messages[i].IsDelivered = true
			}
			if ev.ServerDelivered {
				a.messages[i].IsServerDelivered = true
			}
			if ev.Displayed {
				a.messages[i].SeenDate = time.Now().Format("2006-01-02 15:04:05")
			}
			profDir := a.profileDir
			username := a.auth.Username
			tbl := a.messages[i].Table
			seen := a.messages[i].SeenDate
			go updateOMLogReceipt(profDir, username, tbl, a.messages[i].MessageID, ev.Delivered, ev.ServerDelivered, seen)
			break
		}
	}
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:receipt", map[string]any{
			"messageId":       ev.MessageID,
			"delivered":       ev.Delivered,
			"serverDelivered": ev.ServerDelivered,
			"displayed":       ev.Displayed,
		})
	}
}

func (a *App) handleXMPPDisconnect(err error) {
	a.mu.Lock()
	if a.xmpp == nil {
		a.mu.Unlock()
		return
	}
	a.xmpp = nil
	a.status.Connected = false
	if err != nil {
		a.status.Error = "Disconnected: " + err.Error()
	} else {
		a.status.Error = "Disconnected from server"
	}
	statusCopy := a.status
	canReconnect := !a.quitting && a.auth.Authenticated && a.lastPassword != "" && !a.reconnecting
	if canReconnect {
		a.reconnecting = true
	}
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
	}
	if canReconnect {
		go a.reconnectLoop()
	}
}

func (a *App) reconnectLoop() {
	delays := []time.Duration{3 * time.Second, 6 * time.Second, 12 * time.Second, 20 * time.Second, 30 * time.Second}
	for attempt := 0; ; attempt++ {
		wait := delays[len(delays)-1]
		if attempt < len(delays) {
			wait = delays[attempt]
		}
		select {
		case <-a.stopCh:
			return
		case <-time.After(wait):
		}
		a.mu.RLock()
		shouldTry := !a.quitting && a.auth.Authenticated && a.xmpp == nil && a.lastPassword != ""
		host, port, user, pass, rem := a.auth.Host, a.auth.Port, a.auth.Username, a.lastPassword, a.auth.Remember
		a.mu.RUnlock()
		if !shouldTry {
			a.mu.Lock()
			a.reconnecting = false
			a.mu.Unlock()
			return
		}
		if _, err := a.Login(host, port, user, pass, rem); err == nil {
			return
		}
	}
}

func (a *App) TriggerReconnect() {
	a.mu.Lock()
	if a.quitting || !a.auth.Authenticated || a.lastPassword == "" {
		a.mu.Unlock()
		return
	}
	old := a.xmpp
	if old != nil {
		a.xmpp = nil
	}
	already := a.reconnecting
	a.reconnecting = true
	a.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if !already {
		go a.reconnectLoop()
	}
}

func (a *App) resolveTargetJID(targetName, targetKey string, isRoom bool) string {
	k := strings.TrimSpace(targetKey)
	if isRoom {
		return k
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.meta != nil && targetName != "" {
		if c, ok := a.meta.UsersByName[strings.ToLower(strings.TrimSpace(targetName))]; ok {
			if c.ServerUserID > 0 {
				return fmt.Sprintf("%d@a", c.ServerUserID)
			}
			if strings.TrimSpace(c.UserKey) != "" {
				return strings.TrimSpace(c.UserKey)
			}
		}
	}
	if k != "" {
		if !strings.Contains(k, "@") {
			return k + "@a"
		}
		return k
	}
	return ""
}

func (a *App) updateLoop() {
	select {
	case <-a.stopCh:
		return
	case <-time.After(2 * time.Second):
	}
	a.checkAndEmitUpdate()

	ticker := time.NewTicker(30 * time.Minute)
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

	// Never send saved password back to frontend JS
	safeCfg := a.config
	safeCfg.SavedPassword = ""

	return BootstrapData{
		Auth:            a.auth,
		Status:          a.status,
		Config:          safeCfg,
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
	a.loadLocalHistory()
	_ = a.SyncBacklog(3)
	return a.GetBootstrap()
}

func (a *App) SyncBacklog(days int) error {
	a.mu.RLock()
	client := a.xmpp
	connected := a.status.Connected
	var lastMsgID, lastUTC string
	for i := len(a.messages) - 1; i >= 0; i-- {
		m := a.messages[i]
		if strings.TrimSpace(m.MessageID) != "" {
			lastMsgID = strings.TrimSpace(m.MessageID)
			if parsed, err := time.ParseInLocation("2006-01-02 15:04:05", m.Date+" "+m.Time, time.Local); err == nil {
				lastUTC = parsed.UTC().Format("2006-01-02 15:04:05")
			}
			break
		}
	}
	a.mu.RUnlock()
	if client == nil || !connected {
		return nil
	}
	return client.RequestBacklogSync(lastMsgID, lastUTC, days)
}

func (a *App) LoadOlderMonth() BootstrapData {
	a.mu.Lock()
	if a.monthsToLoad < len(a.availableMonths) {
		a.monthsToLoad++
	}
	a.mu.Unlock()
	a.loadLocalHistory()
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
	a.mu.RLock()
	client := a.xmpp
	selfName := a.status.SelfName
	a.mu.RUnlock()

	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in to Output Messenger server"}, fmt.Errorf("not signed in")
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "chat"
	}

	if mode == "status" {
		presType, show := presenceArgsForStatus(req.StatusText)
		a.mu.RLock()
		personalMsg := strings.TrimSpace(a.status.PersonalMessage)
		a.mu.RUnlock()
		if err := client.SendPresence(presType, show, personalMsg); err != nil {
			return SendResult{OK: false, Detail: err.Error()}, err
		}
		a.mu.Lock()
		a.status.MyStatus = req.StatusText
		var contactsCopy []Contact
		var roomsCopy []Chatroom
		dirChanged := false
		if a.meta != nil {
			myBare := bareJID(a.auth.MyJID)
			selfLower := strings.ToLower(strings.TrimSpace(a.status.SelfName))
			for i := range a.meta.Contacts {
				c := &a.meta.Contacts[i]
				if (myBare != "" && strings.EqualFold(bareJID(c.UserKey), myBare)) ||
					(selfLower != "" && strings.EqualFold(strings.TrimSpace(c.DisplayName), selfLower)) {
					c.Status = req.StatusText
					if c.ServerUserID > 0 {
						a.meta.UsersByServerID[c.ServerUserID] = *c
					}
					if c.DisplayName != "" {
						a.meta.UsersByName[strings.ToLower(c.DisplayName)] = *c
					}
					dirChanged = true
				}
			}
			if dirChanged {
				contactsCopy = append([]Contact{}, a.meta.Contacts...)
				roomsCopy = append([]Chatroom{}, a.meta.Chatrooms...)
			}
		}
		statusCopy := a.status
		a.mu.Unlock()
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "om:status", statusCopy)
			if dirChanged {
				runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
					"contacts":  contactsCopy,
					"chatrooms": roomsCopy,
				})
			}
		}
		return SendResult{OK: true, Detail: "Status set to " + req.StatusText, Method: "xmpp"}, nil
	}

	isRoom := req.TargetType == "room"
	toJID := a.resolveTargetJID(req.TargetName, req.TargetKey, isRoom)
	if toJID == "" {
		return SendResult{OK: false, Detail: "Could not resolve recipient JID"}, fmt.Errorf("unknown recipient JID")
	}

	if mode == "buzz" {
		if isRoom {
			return SendResult{OK: false, Detail: "Buzz is only supported in Direct Messages"}, fmt.Errorf("buzz is DM-only")
		}
		msgID, err := client.SendBuzz(toJID)
		if err != nil {
			return SendResult{OK: false, Detail: err.Error()}, err
		}
		a.recordOutgoing(toJID, req.TargetName, "BUZZ!", msgID, "", false, selfName, false)
		return SendResult{OK: true, Detail: "Sent Buzz", Method: "xmpp"}, nil
	}

	if mode == "file" {
		clean := filepath.Clean(strings.TrimSpace(req.FilePath))
		ext := strings.ToLower(filepath.Ext(clean))
		if (ext == ".md" || ext == ".markdown" || ext == ".txt") && req.Message == "__SEND_MD_CONTENT__" {
			data, err := os.ReadFile(clean)
			if err != nil {
				return SendResult{OK: false, Detail: "Failed to read file: " + err.Error()}, err
			}
			body := string(data)
			if len(body) > 32000 {
				body = body[:32000] + "\n\n...(truncated)"
			}
			msgID, err := client.SendChat(toJID, body, req.ReplyToID, isRoom, req.NeedAck)
			if err != nil {
				return SendResult{OK: false, Detail: err.Error()}, err
			}
			a.recordOutgoing(toJID, req.TargetName, body, msgID, req.ReplyToID, isRoom, selfName, req.NeedAck)
			return SendResult{OK: true, Detail: "Sent Markdown content", Method: "xmpp"}, nil
		}
		info, statErr := os.Stat(clean)
		if statErr != nil {
			return SendResult{OK: false, Detail: "File not found: " + statErr.Error()}, statErr
		}
		caption := strings.TrimSpace(req.Message)
		msgID, err := client.SendFile(toJID, clean, caption, isRoom, req.NeedAck)
		if err != nil {
			a.recordOutgoingFile(toJID, req.TargetName, clean, info.Size(), "", isRoom, selfName, "failed", caption, req.NeedAck)
			return SendResult{OK: false, Detail: err.Error()}, err
		}
		a.recordOutgoingFile(toJID, req.TargetName, clean, info.Size(), msgID, isRoom, selfName, "file sent", caption, req.NeedAck)
		return SendResult{OK: true, Detail: "Sent " + filepath.Base(clean), Method: "xmpp-bytestreams"}, nil
	}

	msgID, err := client.SendChat(toJID, req.Message, req.ReplyToID, isRoom, req.NeedAck)
	if err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}
	a.recordOutgoing(toJID, req.TargetName, req.Message, msgID, req.ReplyToID, isRoom, selfName, req.NeedAck)
	return SendResult{OK: true, Detail: "Sent", Method: "xmpp"}, nil
}

func presenceArgsForStatus(statusText string) (presType, show string) {
	switch strings.ToLower(strings.TrimSpace(statusText)) {
	case "online", "available", "":
		return "", ""
	case "idle":
		return "", "xa"
	case "away", "stepped out":
		return "", "away"
	case "lunch":
		return "", "lunch"
	case "meeting", "in a meeting":
		return "", "meet"
	case "busy", "do not disturb", "dnd":
		return "", "dnd"
	case "invisible":
		return "invisible", ""
	default:
		return "", ""
	}
}

func (a *App) SetPersonalMessage(message string) (SendResult, error) {
	msg := strings.TrimSpace(message)
	if len([]rune(msg)) > 140 {
		msg = string([]rune(msg)[:140])
	}
	a.mu.RLock()
	client := a.xmpp
	curStatus := a.status.MyStatus
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}
	presType, show := presenceArgsForStatus(curStatus)
	if err := client.SendPresence(presType, show, msg); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}
	a.mu.Lock()
	a.status.PersonalMessage = msg
	a.config.PersonalMessage = msg
	var contactsCopy []Contact
	var roomsCopy []Chatroom
	if a.meta != nil {
		myBare := bareJID(a.auth.MyJID)
		selfLower := strings.ToLower(strings.TrimSpace(a.status.SelfName))
		for i := range a.meta.Contacts {
			c := &a.meta.Contacts[i]
			if (myBare != "" && strings.EqualFold(bareJID(c.UserKey), myBare)) ||
				(selfLower != "" && strings.EqualFold(strings.TrimSpace(c.DisplayName), selfLower)) {
				c.PersonalMessage = msg
			}
		}
		contactsCopy = append([]Contact(nil), a.meta.Contacts...)
		roomsCopy = append([]Chatroom(nil), a.meta.Chatrooms...)
	}
	cfgCopy := a.config
	statusCopy := a.status
	a.mu.Unlock()
	_ = saveConfigFile(cfgCopy)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:status", statusCopy)
		if len(contactsCopy) > 0 {
			runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
				"contacts":  contactsCopy,
				"chatrooms": roomsCopy,
			})
		}
	}
	if msg == "" {
		return SendResult{OK: true, Detail: "Personal message cleared", Method: "xmpp"}, nil
	}
	return SendResult{OK: true, Detail: "Personal message updated", Method: "xmpp"}, nil
}

func (a *App) recordOutgoing(toJID, targetName, body, msgID, replyToID string, isRoom bool, selfName string, needAck bool) {
	now := time.Now()
	msg := Message{
		Table:             "M" + now.Format("200601"),
		LogID:             now.UnixNano(),
		Date:              now.Format("2006-01-02"),
		Time:              now.Format("15:04:05"),
		Type:              "S",
		From:              selfName,
		To:                targetName,
		PeerName:          targetName,
		ChatKey:           toJID,
		IsOutgoing:        true,
		IsChatroom:        isRoom,
		MessageID:         msgID,
		ReplyMessageID:    replyToID,
		Message:           body,
		IsBuzz:            strings.EqualFold(strings.TrimSpace(body), "BUZZ!"),
		IsAcknowledgement: needAck,
		IsServerDelivered: true,
	}
	if isRoom {
		msg.Room = targetName
		msg.GroupChatKey = toJID
		msg.ConvoKey = "room:" + toJID
	} else {
		msg.ConvoKey = "dm:" + strings.ToLower(strings.TrimSpace(targetName))
	}

	a.mu.Lock()
	a.messages = append(a.messages, msg)
	a.status.MessageCount = len(a.messages)
	a.status.LastSync = now.Format("15:04:05")
	profDir := a.profileDir
	username := a.auth.Username
	a.mu.Unlock()

	go upsertOMLogMessage(profDir, username, msg)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:message", msg)
	}
}

func formatByteSize(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *App) recordOutgoingFile(toJID, targetName, filePath string, size int64, msgID string, isRoom bool, selfName string, fileMode string, caption string, needAck bool) {
	now := time.Now()
	failed := strings.EqualFold(strings.TrimSpace(fileMode), "failed")
	msg := Message{
		Table:             "M" + now.Format("200601"),
		LogID:             now.UnixNano(),
		Date:              now.Format("2006-01-02"),
		Time:              now.Format("15:04:05"),
		Type:              "S",
		From:              selfName,
		To:                targetName,
		PeerName:          targetName,
		ChatKey:           toJID,
		IsOutgoing:        true,
		IsChatroom:        isRoom,
		IsFile:            true,
		FileName:          filepath.Base(filePath),
		FilePath:          filePath,
		FileSize:          formatByteSize(size),
		FileMode:          fileMode,
		FileDescription:   strings.TrimSpace(caption),
		IsAcknowledgement: needAck,
		MessageID:         msgID,
		IsServerDelivered: !failed,
	}
	if isRoom {
		msg.Room = targetName
		msg.GroupChatKey = toJID
		msg.ConvoKey = "room:" + toJID
	} else {
		msg.ConvoKey = "dm:" + strings.ToLower(strings.TrimSpace(targetName))
	}

	a.mu.Lock()
	if !isRoom && a.meta != nil {
		if c, ok := a.meta.UsersByName[strings.ToLower(strings.TrimSpace(targetName))]; ok && c.ServerUserID > 0 {
			msg.UserID = c.ServerUserID
		} else if id, err := strconv.ParseInt(jidLocalPart(bareJID(toJID)), 10, 64); err == nil && id > 0 {
			msg.UserID = id
		}
	}
	a.messages = append(a.messages, msg)
	a.status.MessageCount = len(a.messages)
	a.status.LastSync = now.Format("15:04:05")
	profDir := a.profileDir
	username := a.auth.Username
	a.mu.Unlock()

	go upsertOMLogMessage(profDir, username, msg)

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:message", msg)
	}
}

func (a *App) ReactToMessage(req ReactRequest) (SendResult, error) {
	a.mu.RLock()
	client := a.xmpp
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}
	toJID := strings.TrimSpace(req.ChatKey)
	if toJID == "" {
		return SendResult{OK: false, Detail: "Missing recipient chat key"}, fmt.Errorf("missing chat key")
	}
	if !req.IsRoom && !strings.Contains(toJID, "@") {
		toJID += "@a"
	}
	if err := client.SendReaction(toJID, req.MessageID, req.Emoji, req.Table, req.IsRoom); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}
	// Persist own reaction in memory & OMLog.db3 and broadcast om:reaction so UI & restarts stay in sync
	a.mu.Lock()
	reactor := a.auth.DisplayName
	if reactor == "" {
		reactor = a.status.SelfName
	}
	if reactor == "" {
		reactor = a.auth.Username
	}
	nowTS := time.Now().Format("2006-01-02 15:04:05")
	for i := len(a.messages) - 1; i >= 0; i-- {
		if a.messages[i].MessageID == req.MessageID {
			entries := strings.Split(a.messages[i].ReactedUsers, ";")
			kept := make([]string, 0, len(entries)+1)
			for _, e := range entries {
				e = strings.TrimSpace(e)
				if e == "" {
					continue
				}
				parts := strings.Split(e, "||")
				if len(parts) >= 2 && strings.EqualFold(strings.TrimSpace(parts[0]), reactor) {
					continue
				}
				kept = append(kept, e)
			}
			if req.Emoji != "" {
				kept = append(kept, fmt.Sprintf("%s||%s||%s", reactor, req.Emoji, nowTS))
			}
			a.messages[i].ReactedUsers = strings.Join(kept, ";")
			profDir := a.profileDir
			username := a.auth.Username
			tbl := a.messages[i].Table
			reacted := a.messages[i].ReactedUsers
			go updateOMLogReaction(profDir, username, tbl, req.MessageID, reacted)
			break
		}
	}
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:reaction", map[string]any{
			"messageId": req.MessageID,
			"reactor":   reactor,
			"emoji":     req.Emoji,
		})
	}
	detail := "Removed reaction"
	if req.Emoji != "" {
		detail = "Reacted " + req.Emoji
	}
	return SendResult{OK: true, Detail: detail, Method: "xmpp"}, nil
}

func (a *App) SendTyping(targetName, targetKey string, isRoom, typing bool) {
	a.mu.RLock()
	client := a.xmpp
	a.mu.RUnlock()
	if client == nil {
		return
	}
	toJID := a.resolveTargetJID(targetName, targetKey, isRoom)
	if toJID == "" {
		return
	}
	_ = client.SendTyping(toJID, isRoom, typing)
}

func (a *App) PickFileToSend() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("window not ready")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select file to send",
	})
}

func (a *App) PickFilesToSend() ([]string, error) {
	if a.ctx == nil {
		return nil, fmt.Errorf("window not ready")
	}
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select files or images to send",
	})
}

func (a *App) PickWallpaper() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("window not ready")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select chat wallpaper image",
		Filters: []runtime.FileFilter{
			{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp;*.gif)", Pattern: "*.png;*.jpg;*.jpeg;*.webp;*.gif"},
		},
	})
}

func (a *App) SaveConfig(cfg AppConfig) (AppConfig, error) {
	a.mu.Lock()
	// Preserve stored auth & list fields BEFORE normalizeConfig converts nil slices to empty slices
	cfg.ServerHost = a.config.ServerHost
	cfg.ServerPort = a.config.ServerPort
	cfg.Username = a.config.Username
	cfg.SavedPassword = a.config.SavedPassword
	cfg.RememberLogin = a.config.RememberLogin
	if cfg.StarredKeys == nil {
		cfg.StarredKeys = append([]string{}, a.config.StarredKeys...)
	}
	if cfg.PinnedConvos == nil {
		cfg.PinnedConvos = append([]string{}, a.config.PinnedConvos...)
	}
	if cfg.MutedConvos == nil {
		cfg.MutedConvos = append([]string{}, a.config.MutedConvos...)
	}
	normalizeConfig(&cfg)
	profileChanged := cfg.ProfileDir != a.config.ProfileDir
	a.config = cfg
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.WindowSetAlwaysOnTop(a.ctx, cfg.AlwaysOnTop)
	}
	SetWindowsAutoStart(cfg.AutoStart)
	a.PreviewAppIcon(cfg.Theme, cfg.Accent)
	if err := saveConfigFile(cfg); err != nil {
		return cfg, err
	}
	if profileChanged {
		a.loadLocalHistory()
	}
	safe := cfg
	safe.SavedPassword = ""
	return safe, nil
}

func (a *App) PreviewAppIcon(theme, accent string) {
	a.mu.RLock()
	tray := a.tray
	a.mu.RUnlock()
	if tray != nil {
		go tray.SetDynamicIcon("Outpost", theme, accent)
	}
}

func (a *App) CheckForUpdates() UpdateInfo {
	info := fetchLatestReleaseInfo()
	a.mu.Lock()
	a.lastUpdate = &info
	a.mu.Unlock()
	return info
}

func (a *App) InstallUpdate(downloadURL string) error {
	return downloadAndApplyUpdate(a.ctx, downloadURL, a.prepareForUpdateExit)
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
	return openLocalFile(clean)
}

func (a *App) OpenFileLocation(filePath string) error {
	if filePath == "" {
		return fmt.Errorf("empty file path")
	}
	return revealLocalFile(filepath.Clean(filePath))
}

func (a *App) CopyFileToClipboard(filePath string) error {
	if filePath == "" {
		return fmt.Errorf("empty file path")
	}
	clean := filepath.Clean(filePath)
	if _, err := os.Stat(clean); err != nil {
		return fmt.Errorf("file not found on disk")
	}
	return copyFileToWindowsClipboard(clean)
}

func (a *App) resolveLocalImagePath(filePath string) string {
	raw := strings.TrimSpace(filePath)
	if raw == "" {
		return ""
	}
	clean := filepath.Clean(raw)
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		return clean
	}
	base := filepath.Base(clean)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}
	a.mu.RLock()
	prof := a.profileDir
	a.mu.RUnlock()

	searchRoots := []string{
		resolveSharedFilesDir(prof, "Received Files", "Outpost"),
		resolveSharedFilesDir(prof, "Screenshots", "Outpost-Screenshots"),
	}
	if prof != "" {
		searchRoots = append(searchRoots, filepath.Join(prof, "Received Files"), filepath.Join(prof, "Screenshots"))
	}
	seen := make(map[string]bool)
	for _, root := range searchRoots {
		root = filepath.Clean(root)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		direct := filepath.Join(root, base)
		if info, err := os.Stat(direct); err == nil && !info.IsDir() {
			return direct
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for i := len(entries) - 1; i >= 0; i-- {
			if !entries[i].IsDir() {
				continue
			}
			cand := filepath.Join(root, entries[i].Name(), base)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	return ""
}

func (a *App) GetImageDataURL(filePath string) (string, error) {
	if strings.TrimSpace(filePath) == "" {
		return "", fmt.Errorf("empty path")
	}
	resolved := a.resolveLocalImagePath(filePath)
	if resolved == "" {
		return "", fmt.Errorf("image file not found")
	}
	ext := strings.ToLower(filepath.Ext(resolved))
	var fallbackMime string
	switch ext {
	case ".png":
		fallbackMime = "image/png"
	case ".jpg", ".jpeg", ".jfif":
		fallbackMime = "image/jpeg"
	case ".gif":
		fallbackMime = "image/gif"
	case ".webp":
		fallbackMime = "image/webp"
	case ".bmp":
		fallbackMime = "image/bmp"
	case ".avif":
		fallbackMime = "image/avif"
	case ".ico":
		fallbackMime = "image/x-icon"
	case ".svg":
		fallbackMime = "image/svg+xml"
	default:
		return "", fmt.Errorf("not an image")
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 25*1024*1024 {
		return "", fmt.Errorf("image unavailable or too large")
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", err
	}
	mime := fallbackMime
	if ext != ".svg" {
		if detected := http.DetectContentType(data); strings.HasPrefix(detected, "image/") {
			mime = detected
		}
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func (a *App) GetTextFileContent(path string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(path))
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("path is a directory")
	}
	if info.Size() > 256*1024 {
		return "", fmt.Errorf("file too large for preview (>256 KB)")
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (a *App) SavePastedFile(fileName, dataBase64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(dataBase64))
	if err != nil {
		return "", fmt.Errorf("invalid base64 data: %w", err)
	}
	if len(raw) == 0 {
		return "", fmt.Errorf("empty pasted file")
	}
	if len(raw) > 25*1024*1024 {
		return "", fmt.Errorf("pasted file exceeds 25 MB limit")
	}
	a.mu.RLock()
	prof := a.profileDir
	a.mu.RUnlock()
	dir := resolveSharedFilesDir(prof, "Screenshots", "Outpost-Screenshots")
	safe := filepath.Base(strings.TrimSpace(fileName))
	if safe == "" || safe == "." || safe == string(filepath.Separator) {
		safe = "clipboard.png"
	}
	outPath := filepath.Join(dir, fmt.Sprintf("%d_%s", time.Now().UnixMilli(), safe))
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

func (a *App) MarkMessagesRead(targetKey, targetName string, isRoom bool, msgIDs []string) int {
	if len(msgIDs) == 0 {
		return 0
	}
	a.mu.RLock()
	client := a.xmpp
	connected := a.status.Connected
	a.mu.RUnlock()
	if client == nil || !connected {
		return 0
	}
	toJID := a.resolveTargetJID(targetName, targetKey, isRoom)
	if toJID == "" {
		return 0
	}
	// Cap to most recent 25 IDs per batch to avoid flooding on old threads
	if len(msgIDs) > 25 {
		msgIDs = msgIDs[len(msgIDs)-25:]
	}
	sent := 0
	var toSend []string
	a.mu.RLock()
	for _, id := range msgIDs {
		id = strings.TrimSpace(id)
		if id == "" || a.sentReadIDs[id] {
			continue
		}
		toSend = append(toSend, id)
	}
	a.mu.RUnlock()

	acked := make(map[string]bool, len(toSend))
	for _, id := range toSend {
		if err := client.SendReadReceipt(toJID, id, isRoom); err == nil {
			acked[id] = true
			sent++
		}
	}
	if len(acked) > 0 {
		a.mu.Lock()
		if a.sentReadIDs == nil || len(a.sentReadIDs) > 5000 {
			a.sentReadIDs = make(map[string]bool)
		}
		for id := range acked {
			a.sentReadIDs[id] = true
		}
		profDir := a.profileDir
		username := a.auth.Username
		for i := range a.messages {
			if acked[a.messages[i].MessageID] && a.messages[i].IsUnread {
				a.messages[i].IsUnread = false
				tbl := a.messages[i].Table
				id := a.messages[i].MessageID
				go updateOMLogRead(profDir, username, tbl, id)
			}
		}
		a.mu.Unlock()
	}
	return sent
}

func (a *App) DismissNotification() {
	a.mu.RLock()
	tray := a.tray
	a.mu.RUnlock()
	if tray != nil {
		tray.DismissToast()
	}
}

func (a *App) NotifyUser(title, body string, urgent bool, convoKey string) {
	a.mu.Lock()
	tray := a.tray
	enabled := a.config.DesktopNotifications
	compact := !a.config.NotificationPreview
	dnd := a.config.DoNotDisturb
	flash := a.config.FlashTaskbar
	if convoKey != "" {
		a.lastNotifConvo = convoKey
	}
	a.mu.Unlock()
	if dnd || (!enabled && !urgent) {
		return
	}
	if tray != nil {
		tray.Notify(title, body, urgent, compact)
	}
	if flash || urgent {
		FlashAppWindow("Outpost", urgent)
	}
}

func (a *App) PopWindowForBuzz() {
	if a.ctx == nil {
		return
	}
	a.mu.RLock()
	enabled := a.config.BuzzBringToFront
	dnd := a.config.DoNotDisturb
	alwaysOnTop := a.config.AlwaysOnTop
	wasMax := a.wasMaximized
	a.mu.RUnlock()
	if !enabled || dnd {
		return
	}
	go func() {
		if runtime.WindowIsMinimised(a.ctx) {
			runtime.WindowUnminimise(a.ctx)
		}
		runtime.WindowShow(a.ctx)
		if wasMax && !runtime.WindowIsMaximised(a.ctx) {
			runtime.WindowMaximise(a.ctx)
		}
		ForcePopWindowToFront("Outpost", alwaysOnTop)
	}()
}

func (a *App) ShakeWindow() {
	if a.ctx == nil {
		return
	}
	a.mu.RLock()
	bringToFront := a.config.BuzzBringToFront
	dnd := a.config.DoNotDisturb
	alwaysOnTop := a.config.AlwaysOnTop
	a.mu.RUnlock()
	go func() {
		if bringToFront && !dnd {
			if runtime.WindowIsMinimised(a.ctx) {
				runtime.WindowUnminimise(a.ctx)
			}
			runtime.WindowShow(a.ctx)
			ForcePopWindowToFront("Outpost", alwaysOnTop)
		}
		FlashAppWindow("Outpost", true)
		if runtime.WindowIsMaximised(a.ctx) {
			return
		}
		x, y := runtime.WindowGetPosition(a.ctx)
		offsets := []int{-12, 12, -10, 10, -7, 7, -4, 4, 0}
		for _, dx := range offsets {
			runtime.WindowSetPosition(a.ctx, x+dx, y)
			time.Sleep(36 * time.Millisecond)
		}
	}()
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
	if a.ctx == nil {
		return
	}
	a.mu.RLock()
	closeToTray := a.config.CloseToTray
	a.mu.RUnlock()
	if closeToTray {
		a.mu.Lock()
		a.wasMaximized = runtime.WindowIsMaximised(a.ctx)
		a.mu.Unlock()
		runtime.WindowHide(a.ctx)
		return
	}
	a.QuitApp()
}

func (a *App) QuitApp() {
	a.mu.Lock()
	a.quitting = true
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}
