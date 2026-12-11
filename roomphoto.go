package main

import (
	"archive/zip"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Room profile photos mirror Output Messenger's RoomProfileHelper:
// local copies live in <profile>\Chatroom (main), Chatroom\Big (original)
// and Chatroom\Small (38px), named by the server photo key. The client
// database om_chatroom.photo_key holds the current key per room.

func loadRoomAvatarDataURL(profileDir, photoKey string) string {
	key := strings.TrimSpace(photoKey)
	if key == "" || strings.TrimSpace(profileDir) == "" {
		return ""
	}
	base := filepath.Join(profileDir, "Chatroom")
	for _, p := range profilePhotoCandidates(base, key) {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 512*1024 {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil || len(data) == 0 {
			continue
		}
		return "data:" + detectImageMIME(data) + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return ""
}

func roomPhotoFileExists(profileDir, photoKey string) bool {
	return loadRoomAvatarDataURL(profileDir, photoKey) != ""
}

func writeRoomProfilePhoto(profileDir, fileName string, data []byte) {
	if strings.TrimSpace(profileDir) == "" || strings.TrimSpace(fileName) == "" || len(data) == 0 {
		return
	}
	for _, sub := range []string{"Chatroom", filepath.Join("Chatroom", "Big"), filepath.Join("Chatroom", "Small")} {
		dir := filepath.Join(profileDir, sub)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, fileName), data, 0o644)
	}
}

// handleRoomProfileZip processes a cmd='115' download ZIP. Entries are named
// "<roomKey>@D@<photoKey>" per ChatRoomProfileHelper.MakeZipFile server-side.
func (a *App) handleRoomProfileZip(zipPath string) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return
	}
	defer r.Close()

	a.mu.RLock()
	profDir := a.profileDir
	a.mu.RUnlock()

	type roomPhotoUpdate struct {
		roomKey  string
		photoKey string
		dataURL  string
	}
	var updates []roomPhotoUpdate
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(f.Name)
		parts := strings.SplitN(base, "@D@", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			continue
		}
		roomKey := strings.TrimSpace(parts[0])
		photoKey := strings.TrimSpace(parts[1])
		rc, openErr := f.Open()
		if openErr != nil {
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, 2*1024*1024))
		_ = rc.Close()
		if readErr != nil || len(data) == 0 {
			continue
		}
		writeRoomProfilePhoto(profDir, photoKey, data)
		updateOMDBChatRoomPhotoKey(profDir, roomKey, photoKey)
		updates = append(updates, roomPhotoUpdate{
			roomKey:  roomKey,
			photoKey: photoKey,
			dataURL:  "data:" + detectImageMIME(data) + ";base64," + base64.StdEncoding.EncodeToString(data),
		})
	}
	if len(updates) == 0 {
		return
	}
	logFileRxLine("ROOMPHOTO zip applied=%d", len(updates))

	a.mu.Lock()
	var contactsCopy []Contact
	var roomsCopy []Chatroom
	if a.meta != nil {
		for _, up := range updates {
			for i := range a.meta.Chatrooms {
				rc := &a.meta.Chatrooms[i]
				if strings.EqualFold(bareJID(rc.Key), bareJID(up.roomKey)) || strings.EqualFold(bareJID(rc.NewKey), bareJID(up.roomKey)) {
					rc.PhotoKey = up.photoKey
					rc.AvatarURL = up.dataURL
				}
			}
		}
		contactsCopy = append([]Contact(nil), a.meta.Contacts...)
		roomsCopy = append([]Chatroom(nil), a.meta.Chatrooms...)
	}
	a.mu.Unlock()

	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
			"contacts":  contactsCopy,
			"chatrooms": roomsCopy,
		})
	}
}

// handleRoomPhotoKey processes a cmd='114' broadcast: the server announces a
// new photo key for a room. Update local state and pull the file if missing.
func (a *App) handleRoomPhotoKey(roomBare, photoKey string) {
	roomBare = strings.TrimSpace(roomBare)
	photoKey = strings.TrimSpace(photoKey)
	if roomBare == "" || photoKey == "" {
		return
	}
	logFileRxLine("ROOMPHOTO cmd114 room=%s key=%s", roomBare, photoKey)

	a.mu.Lock()
	profDir := a.profileDir
	changed := false
	if a.meta != nil {
		for i := range a.meta.Chatrooms {
			rc := &a.meta.Chatrooms[i]
			if strings.EqualFold(bareJID(rc.Key), bareJID(roomBare)) || strings.EqualFold(bareJID(rc.NewKey), bareJID(roomBare)) {
				rc.PhotoKey = photoKey
				rc.AvatarURL = loadRoomAvatarDataURL(profDir, photoKey)
				changed = true
			}
		}
	}
	var roomsCopy []Chatroom
	var contactsCopy []Contact
	if a.meta != nil {
		roomsCopy = append([]Chatroom(nil), a.meta.Chatrooms...)
		contactsCopy = append([]Contact(nil), a.meta.Contacts...)
	}
	client := a.xmpp
	a.mu.Unlock()

	if changed {
		updateOMDBChatRoomPhotoKey(profDir, roomBare, photoKey)
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
				"contacts":  contactsCopy,
				"chatrooms": roomsCopy,
			})
		}
	}
	if client != nil && !roomPhotoFileExists(profDir, photoKey) {
		_ = client.RequestDownloadRoomProfiles([]string{roomBare})
	}
}

// requestMissingRoomPhotos sends the cmd='115' sync for rooms whose photo key
// is known but whose file is not present locally.
func (a *App) requestMissingRoomPhotos() {
	a.mu.RLock()
	profDir := a.profileDir
	client := a.xmpp
	var keys []string
	if a.meta != nil {
		for _, rc := range a.meta.Chatrooms {
			if strings.TrimSpace(rc.PhotoKey) == "" {
				continue
			}
			if rc.AvatarURL != "" || roomPhotoFileExists(profDir, rc.PhotoKey) {
				continue
			}
			key := bareJID(rc.Key)
			if key == "" {
				key = bareJID(rc.NewKey)
			}
			if key != "" {
				keys = append(keys, key)
			}
		}
	}
	a.mu.RUnlock()
	if client != nil && len(keys) > 0 {
		logFileRxLine("ROOMPHOTO sync request=%d", len(keys))
		_ = client.RequestDownloadRoomProfiles(keys)
	}
}

type RoomPhotoUploadRequest struct {
	ChatKey  string `json:"chatKey"`
	FilePath string `json:"filePath"`
}

// UploadRoomPhoto changes a room's display photo (RoomProfileHelper.SendProfileAsFile).
func (a *App) UploadRoomPhoto(req RoomPhotoUploadRequest) (SendResult, error) {
	a.mu.RLock()
	client := a.xmpp
	profDir := a.profileDir
	roomBare := ""
	if a.meta != nil {
		want := strings.ToLower(strings.TrimSpace(req.ChatKey))
		for _, rc := range a.meta.Chatrooms {
			if strings.EqualFold(bareJID(rc.Key), want) || strings.EqualFold(bareJID(rc.NewKey), want) || strings.EqualFold(rc.Key, want) || strings.EqualFold(rc.NewKey, want) {
				roomBare = bareJID(rc.Key)
				if roomBare == "" {
					roomBare = bareJID(rc.NewKey)
				}
				break
			}
		}
	}
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}
	if roomBare == "" {
		return SendResult{OK: false, Detail: "Unknown room"}, fmt.Errorf("unknown room")
	}
	photoJPEG, err := encodeProfileJPEG(strings.TrimSpace(req.FilePath))
	if err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}
	photoKey := fmt.Sprintf("RP%s%s.jpg", generateHexID(6), time.Now().Format("0102150405"))
	tmpPhoto := filepath.Join(os.TempDir(), photoKey)
	if err := os.WriteFile(tmpPhoto, photoJPEG, 0o600); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}
	uploadErr := client.UploadRoomProfilePhoto(roomBare, tmpPhoto)
	_ = os.Remove(tmpPhoto)
	if uploadErr != nil {
		return SendResult{OK: false, Detail: uploadErr.Error()}, uploadErr
	}
	writeRoomProfilePhoto(profDir, photoKey, photoJPEG)
	updateOMDBChatRoomPhotoKey(profDir, roomBare, photoKey)
	dataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(photoJPEG)

	a.mu.Lock()
	var contactsCopy []Contact
	var roomsCopy []Chatroom
	if a.meta != nil {
		for i := range a.meta.Chatrooms {
			rc := &a.meta.Chatrooms[i]
			if strings.EqualFold(bareJID(rc.Key), bareJID(roomBare)) || strings.EqualFold(bareJID(rc.NewKey), bareJID(roomBare)) {
				rc.PhotoKey = photoKey
				rc.AvatarURL = dataURL
			}
		}
		contactsCopy = append([]Contact(nil), a.meta.Contacts...)
		roomsCopy = append([]Chatroom(nil), a.meta.Chatrooms...)
	}
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
			"contacts":  contactsCopy,
			"chatrooms": roomsCopy,
		})
	}
	return SendResult{OK: true, Detail: "Room photo updated", Method: "xmpp"}, nil
}
