package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type ProfileData struct {
	DisplayName     string `json:"displayName"`
	GroupName       string `json:"groupName"`
	Title           string `json:"title"`
	Email           string `json:"email"`
	Phone           string `json:"phone"`
	PersonalMessage string `json:"personalMessage"`
	Status          string `json:"status"`
	AvatarURL       string `json:"avatarUrl"`
	IsSelf          bool   `json:"isSelf"`
}

type ProfileUpdateRequest struct {
	Title       string `json:"title"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	PhotoPath   string `json:"photoPath"`
	RemovePhoto bool   `json:"removePhoto"`
}

// encodeProfileJPEG loads a PNG/JPEG image, center-crops it to a square,
// scales it down to 256x256 (nearest/bilinear), and encodes as JPEG for Output Messenger vCard/profile upload.
func encodeProfileJPEG(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("unsupported image format (use PNG or JPG): %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid image dimensions")
	}

	side := w
	if h < side {
		side = h
	}
	offX := b.Min.X + (w-side)/2
	offY := b.Min.Y + (h-side)/2

	const dstSize = 256
	outSize := side
	if outSize > dstSize {
		outSize = dstSize
	}
	dst := image.NewRGBA(image.Rect(0, 0, outSize, outSize))
	for y := 0; y < outSize; y++ {
		sy := offY + (y*side)/outSize
		for x := 0; x < outSize; x++ {
			sx := offX + (x*side)/outSize
			dst.Set(x, y, src.At(sx, sy))
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 86}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *App) PickProfilePhoto() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("window not ready")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Choose Profile Picture",
		Filters: []runtime.FileFilter{
			{DisplayName: "Images (*.png;*.jpg;*.jpeg)", Pattern: "*.png;*.jpg;*.jpeg"},
		},
	})
}

func (a *App) GetUserProfile(chatKey, displayName string) ProfileData {
	chatKey = strings.TrimSpace(chatKey)
	displayName = strings.TrimSpace(displayName)

	a.mu.RLock()
	client := a.xmpp
	myBare := bareJID(a.auth.MyJID)
	selfName := a.status.SelfName
	if selfName == "" {
		selfName = a.auth.DisplayName
	}
	targetJID := bareJID(chatKey)
	if targetJID == "" && displayName == "" {
		targetJID = myBare
		displayName = selfName
	}
	out := ProfileData{DisplayName: displayName}
	if a.meta != nil {
		for _, c := range a.meta.Contacts {
			cBare := bareJID(c.UserKey)
			if (targetJID != "" && strings.EqualFold(cBare, targetJID)) ||
				(displayName != "" && strings.EqualFold(strings.TrimSpace(c.DisplayName), displayName)) {
				if targetJID == "" && cBare != "" {
					targetJID = cBare
				}
				if out.DisplayName == "" {
					out.DisplayName = c.DisplayName
				}
				out.GroupName = c.GroupName
				out.Title = c.Title
				out.Email = c.Email
				out.Phone = c.Phone
				out.PersonalMessage = c.PersonalMessage
				out.Status = c.Status
				out.AvatarURL = c.AvatarURL
				break
			}
		}
	}
	out.IsSelf = (myBare != "" && strings.EqualFold(targetJID, myBare)) ||
		(selfName != "" && strings.EqualFold(out.DisplayName, selfName))
	if out.IsSelf {
		if out.PersonalMessage == "" {
			out.PersonalMessage = a.status.PersonalMessage
		}
		if out.Status == "" {
			out.Status = a.status.MyStatus
		}
	}
	a.mu.RUnlock()

	if client != nil && targetJID != "" {
		if vc, err := client.FetchVCard(targetJID); err == nil {
			if vc.Title != "" {
				out.Title = vc.Title
			}
			if vc.Email != "" {
				out.Email = vc.Email
			}
			if vc.Phone != "" {
				out.Phone = vc.Phone
			}
			if vc.GroupName != "" && out.GroupName == "" {
				out.GroupName = vc.GroupName
			}
			if vc.PhotoDataURL != "" {
				out.AvatarURL = vc.PhotoDataURL
			}
			// Cache fetched vCard fields back into a.meta.Contacts
			a.mu.Lock()
			if a.meta != nil {
				for i := range a.meta.Contacts {
					c := &a.meta.Contacts[i]
					if strings.EqualFold(bareJID(c.UserKey), targetJID) ||
						(out.DisplayName != "" && strings.EqualFold(strings.TrimSpace(c.DisplayName), out.DisplayName)) {
						if out.Title != "" {
							c.Title = out.Title
						}
						if out.Email != "" {
							c.Email = out.Email
						}
						if out.Phone != "" {
							c.Phone = out.Phone
						}
						if out.AvatarURL != "" {
							c.AvatarURL = out.AvatarURL
						}
					}
				}
			}
			a.mu.Unlock()
		}
	}
	return out
}

func (a *App) GetMyProfile() ProfileData {
	a.mu.RLock()
	myBare := bareJID(a.auth.MyJID)
	selfName := a.status.SelfName
	if selfName == "" {
		selfName = a.auth.DisplayName
	}
	a.mu.RUnlock()
	return a.GetUserProfile(myBare, selfName)
}

func (a *App) SaveMyProfile(req ProfileUpdateRequest) (SendResult, error) {
	a.mu.RLock()
	client := a.xmpp
	a.mu.RUnlock()
	if client == nil {
		return SendResult{OK: false, Detail: "Not signed in"}, fmt.Errorf("not signed in")
	}

	title := strings.TrimSpace(req.Title)
	email := strings.TrimSpace(req.Email)
	phone := strings.TrimSpace(req.Phone)

	var photoJPEG []byte
	var avatarDataURL string
	if !req.RemovePhoto && strings.TrimSpace(req.PhotoPath) != "" {
		var err error
		photoJPEG, err = encodeProfileJPEG(strings.TrimSpace(req.PhotoPath))
		if err != nil {
			return SendResult{OK: false, Detail: err.Error()}, err
		}
		avatarDataURL = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(photoJPEG)
	}

	if err := client.UpdateMyVCard(title, email, phone, photoJPEG, req.RemovePhoto); err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}

	if len(photoJPEG) > 0 {
		// Also upload via Output Messenger's >1.8.1 uploadprofile='1' SI file path asynchronously (non-blocking)
		jpgCopy := append([]byte(nil), photoJPEG...)
		go func() {
			tmpPhoto := filepath.Join(os.TempDir(), "UserPhoto.jpg")
			if os.WriteFile(tmpPhoto, jpgCopy, 0o600) == nil {
				_ = client.UploadProfilePhoto(tmpPhoto)
				_ = os.Remove(tmpPhoto)
			}
		}()
	}

	a.mu.Lock()
	var contactsCopy []Contact
	var roomsCopy []Chatroom
	if a.meta != nil {
		myBare := bareJID(a.auth.MyJID)
		selfLower := strings.ToLower(strings.TrimSpace(a.status.SelfName))
		for i := range a.meta.Contacts {
			c := &a.meta.Contacts[i]
			if (myBare != "" && strings.EqualFold(bareJID(c.UserKey), myBare)) ||
				(selfLower != "" && strings.EqualFold(strings.TrimSpace(c.DisplayName), selfLower)) {
				c.Title = title
				c.Email = email
				c.Phone = phone
				if req.RemovePhoto {
					c.AvatarURL = ""
				} else if avatarDataURL != "" {
					c.AvatarURL = avatarDataURL
				}
			}
		}
		contactsCopy = append([]Contact(nil), a.meta.Contacts...)
		roomsCopy = append([]Chatroom(nil), a.meta.Chatrooms...)
	}
	a.mu.Unlock()

	if a.ctx != nil && len(contactsCopy) > 0 {
		runtime.EventsEmit(a.ctx, "om:directory", map[string]any{
			"contacts":  contactsCopy,
			"chatrooms": roomsCopy,
		})
	}
	return SendResult{OK: true, Detail: "Profile updated", Method: "xmpp"}, nil
}
