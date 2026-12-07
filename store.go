package main

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

type Contact struct {
	UserID          int64  `json:"userId"`
	ServerUserID    int64  `json:"serverUserId"`
	UserKey         string `json:"userKey"`
	DisplayName     string `json:"displayName"`
	GroupName       string `json:"groupName"`
	Email           string `json:"email"`
	Phone           string `json:"phone"`
	PersonalMessage string `json:"personalMessage"`
	Status          string `json:"status"`
	IsActive        bool   `json:"isActive"`
	PinMessage      string `json:"pinMessage"`
	DraftMessage    string `json:"draftMessage"`
}

type ChatroomMember struct {
	ServerUserID int64  `json:"serverUserId"`
	DisplayName  string `json:"displayName"`
	Role         string `json:"role"`
	IsActive     bool   `json:"isActive"`
}

type Chatroom struct {
	ChatroomID  int64            `json:"chatroomId"`
	Key         string           `json:"key"`
	NewKey      string           `json:"newKey"`
	Name        string           `json:"name"`
	PinMessage  string           `json:"pinMessage"`
	AdminOnly   bool             `json:"adminOnly"`
	IsActive    bool             `json:"isActive"`
	LastMsgDate string           `json:"lastMsgDate"`
	Members     []ChatroomMember `json:"members"`
}

type PresetMessage struct {
	ID          int64  `json:"id"`
	Text        string `json:"text"`
	Shortcut    string `json:"shortcut"`
	InstantSend bool   `json:"instantSend"`
}

type CustomStatus struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	ReplyMsg string `json:"replyMsg"`
}

type Message struct {
	Table             string `json:"table"`
	LogID             int64  `json:"logId"`
	Date              string `json:"date"`
	Time              string `json:"time"`
	UserID            int64  `json:"userId"`
	Type              string `json:"type"`
	From              string `json:"from"`
	To                string `json:"to"`
	PeerName          string `json:"peerName"`
	PeerGroup         string `json:"peerGroup"`
	PeerStatus        string `json:"peerStatus"`
	ConvoKey          string `json:"convoKey"`
	IsOutgoing        bool   `json:"isOutgoing"`
	Room              string `json:"room"`
	GroupChatKey      string `json:"groupChatKey"`
	MessageID         string `json:"messageId"`
	ReplyMessageID    string `json:"replyMessageId"`
	Message           string `json:"message"`
	Subject           string `json:"subject"`
	CCName            string `json:"ccName"`
	IsChatroom        bool   `json:"isChatroom"`
	IsGroupchat       bool   `json:"isGroupchat"`
	IsAnnouncement    bool   `json:"isAnnouncement"`
	IsMail            bool   `json:"isMail"`
	IsEdit            bool   `json:"isEdit"`
	IsUnread          bool   `json:"isUnread"`
	IsHTML            bool   `json:"isHtml"`
	IsFile            bool   `json:"isFile"`
	IsVoiceCall       bool   `json:"isVoiceCall"`
	IsDelivered       bool   `json:"isDelivered"`
	IsServerDelivered bool   `json:"isServerDelivered"`
	SeenDate          string `json:"seenDate"`
	ReadDate          string `json:"readDate"`
	ReadUsers         string `json:"readUsers"`
	IsAck             bool   `json:"isAck"`
	IsAcked           bool   `json:"isAcked"`
	AckUsers          string `json:"ackUsers"`
	ReactedUsers      string `json:"reactedUsers"`
	IsPoll            bool   `json:"isPoll"`
	VotedUsers        string `json:"votedUsers"`
	FileName          string `json:"fileName"`
	FilePath          string `json:"filePath"`
	FileSize          string `json:"fileSize"`
	FileDescription   string `json:"fileDescription"`
	Priority          string `json:"priority"`
	IsStarred         bool   `json:"isStarred"`
}

type MetadataCache struct {
	SelfName        string
	Contacts        []Contact
	Rooms           []Chatroom
	Presets         []PresetMessage
	CustomStatuses  []CustomStatus
	UsersByLocalID  map[int64]Contact
	UsersByServerID map[int64]Contact
	UsersByName     map[string]Contact
	RoomsByKey      map[string]Chatroom
	StarredIDs      map[string]bool
}

func newMetadataCache() *MetadataCache {
	return &MetadataCache{
		Contacts:        []Contact{},
		Rooms:           []Chatroom{},
		Presets:         []PresetMessage{},
		CustomStatuses:  []CustomStatus{},
		UsersByLocalID:  make(map[int64]Contact),
		UsersByServerID: make(map[int64]Contact),
		UsersByName:     make(map[string]Contact),
		RoomsByKey:      make(map[string]Chatroom),
		StarredIDs:      make(map[string]bool),
	}
}

func listProfileDirs() []string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		if d, err := os.UserConfigDir(); err == nil {
			appData = d
		}
	}
	root := filepath.Join(appData, "Output Messenger")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}

	type candidate struct {
		dir     string
		modTime int64
	}
	var found []candidate
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		logDB := filepath.Join(dir, "Log", "OMLog.db3")
		if info, err := os.Stat(logDB); err == nil && !info.IsDir() {
			found = append(found, candidate{dir: dir, modTime: info.ModTime().UnixNano()})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		return found[i].modTime > found[j].modTime
	})
	out := make([]string, 0, len(found))
	for _, c := range found {
		out = append(out, c.dir)
	}
	return out
}

func resolveProfileDir(preferred string) string {
	preferred = strings.TrimSpace(preferred)
	if preferred != "" {
		if _, err := os.Stat(filepath.Join(preferred, "Log", "OMLog.db3")); err == nil {
			return preferred
		}
	}
	dirs := listProfileDirs()
	if len(dirs) > 0 {
		return dirs[0]
	}
	return preferred
}

func copyFileShared(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func withDBSnapshot(srcPath, tag string, fn func(*sql.DB) error) error {
	snapDir := filepath.Join(os.TempDir(), "om-receiver-snap")
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		return err
	}
	dstPath := filepath.Join(snapDir, tag+".db3")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dstPath + suffix)
	}
	if err := copyFileShared(srcPath, dstPath); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(srcPath + suffix); err == nil {
			_ = copyFileShared(srcPath+suffix, dstPath+suffix)
		}
	}

	db, err := sql.Open("sqlite", dstPath)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	return fn(db)
}

func toBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func loadMetadataSnapshot(profileDir string) (*MetadataCache, error) {
	cache := newMetadataCache()
	mainDB := filepath.Join(profileDir, "OM.db3")
	if _, err := os.Stat(mainDB); err != nil {
		return cache, err
	}

	err := withDBSnapshot(mainDB, "main", func(db *sql.DB) error {
		// 1. Contacts (keep Local UserID and ServerUserID in SEPARATE maps to avoid ID collisions)
		rows, err := db.Query(`
			SELECT
				COALESCE(user_id, 0),
				COALESCE(server_user_id, 0),
				CAST(COALESCE(user_key, '') AS TEXT),
				CAST(COALESCE(display_name, '') AS TEXT),
				CAST(COALESCE(NULLIF(new_group_name, ''), COALESCE(group_name, '')) AS TEXT),
				CAST(COALESCE(email, '') AS TEXT),
				CAST(COALESCE(phone, '') AS TEXT),
				CAST(COALESCE(personal_message, '') AS TEXT),
				CAST(COALESCE(status, '') AS TEXT),
				CAST(COALESCE(is_active, '1') AS TEXT),
				CAST(COALESCE(pin_message, '') AS TEXT),
				CAST(COALESCE(draft_message, '') AS TEXT),
				CAST(COALESCE(is_hidden, '0') AS TEXT)
			FROM om_user_master
			ORDER BY LOWER(COALESCE(display_name, '')) ASC
		`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var c Contact
				var isActiveStr, isHiddenStr string
				if scanErr := rows.Scan(
					&c.UserID, &c.ServerUserID, &c.UserKey, &c.DisplayName,
					&c.GroupName, &c.Email, &c.Phone, &c.PersonalMessage,
					&c.Status, &isActiveStr, &c.PinMessage, &c.DraftMessage, &isHiddenStr,
				); scanErr == nil {
					c.DisplayName = strings.TrimSpace(c.DisplayName)
					c.GroupName = strings.TrimSpace(c.GroupName)
					c.Status = strings.TrimSpace(c.Status)
					c.IsActive = toBool(isActiveStr)
					if toBool(isHiddenStr) {
						continue
					}
					cache.Contacts = append(cache.Contacts, c)
					if c.UserID > 0 {
						cache.UsersByLocalID[c.UserID] = c
					}
					if c.ServerUserID > 0 {
						cache.UsersByServerID[c.ServerUserID] = c
					}
					if c.DisplayName != "" {
						cache.UsersByName[strings.ToLower(c.DisplayName)] = c
					}
				}
			}
		}

		// 2. Chatrooms & Members
		membersByRoom := make(map[int64][]ChatroomMember)
		mRows, err := db.Query(`
			SELECT
				COALESCE(chatroom_id, 0),
				COALESCE(server_user_id, 0),
				CAST(COALESCE(user_display_name, '') AS TEXT),
				CAST(COALESCE(role, '') AS TEXT),
				CAST(COALESCE(is_active, '1') AS TEXT)
			FROM om_chatroom_user
		`)
		if err == nil {
			defer mRows.Close()
			for mRows.Next() {
				var roomID int64
				var m ChatroomMember
				var activeStr string
				if scanErr := mRows.Scan(&roomID, &m.ServerUserID, &m.DisplayName, &m.Role, &activeStr); scanErr == nil {
					m.IsActive = toBool(activeStr)
					if strings.TrimSpace(m.DisplayName) == "" {
						if c, ok := cache.UsersByServerID[m.ServerUserID]; ok {
							m.DisplayName = c.DisplayName
						}
					}
					membersByRoom[roomID] = append(membersByRoom[roomID], m)
				}
			}
		}

		rRows, err := db.Query(`
			SELECT
				COALESCE(chatroom_id, 0),
				CAST(COALESCE(chatroom_key, '') AS TEXT),
				CAST(COALESCE(chatroom_new_key, '') AS TEXT),
				CAST(COALESCE(NULLIF(chatroom_new_name, ''), COALESCE(chatroom_name, '')) AS TEXT),
				CAST(COALESCE(pin_message, '') AS TEXT),
				CAST(COALESCE(admin_only_chat, '0') AS TEXT),
				CAST(COALESCE(is_active, '1') AS TEXT),
				CAST(COALESCE(last_message_date, '') AS TEXT)
			FROM om_chatroom
			ORDER BY LOWER(COALESCE(NULLIF(chatroom_new_name, ''), COALESCE(chatroom_name, ''))) ASC
		`)
		if err == nil {
			defer rRows.Close()
			for rRows.Next() {
				var r Chatroom
				var adminStr, activeStr string
				if scanErr := rRows.Scan(
					&r.ChatroomID, &r.Key, &r.NewKey, &r.Name,
					&r.PinMessage, &adminStr, &activeStr, &r.LastMsgDate,
				); scanErr == nil {
					r.Name = strings.TrimSpace(r.Name)
					if r.Name == "" {
						r.Name = r.Key
					}
					r.AdminOnly = toBool(adminStr)
					r.IsActive = toBool(activeStr)
					r.Members = membersByRoom[r.ChatroomID]
					if r.Members == nil {
						r.Members = []ChatroomMember{}
					}
					cache.Rooms = append(cache.Rooms, r)
					if r.Key != "" {
						cache.RoomsByKey[r.Key] = r
					}
					if r.NewKey != "" {
						cache.RoomsByKey[r.NewKey] = r
					}
				}
			}
		}

		// 3. Preset messages
		pRows, err := db.Query(`
			SELECT COALESCE(presetmsg_id, 0), CAST(COALESCE(presetmsg, '') AS TEXT), CAST(COALESCE(shortcut, '') AS TEXT), CAST(COALESCE(instantsend, '0') AS TEXT)
			FROM om_preset_message
		`)
		if err == nil {
			defer pRows.Close()
			for pRows.Next() {
				var p PresetMessage
				var inst string
				if pRows.Scan(&p.ID, &p.Text, &p.Shortcut, &inst) == nil && strings.TrimSpace(p.Text) != "" {
					p.InstantSend = toBool(inst)
					cache.Presets = append(cache.Presets, p)
				}
			}
		}

		// 4. Custom statuses
		csRows, err := db.Query(`SELECT COALESCE(cusstatus_id, 0), CAST(COALESCE(status, '') AS TEXT), CAST(COALESCE(replymsg, '') AS TEXT) FROM om_custom_status`)
		if err == nil {
			defer csRows.Close()
			for csRows.Next() {
				var cs CustomStatus
				if csRows.Scan(&cs.ID, &cs.Status, &cs.ReplyMsg) == nil && strings.TrimSpace(cs.Status) != "" {
					cache.CustomStatuses = append(cache.CustomStatuses, cs)
				}
			}
		}

		// 5. Try to find local user display name from om_settings
		sRows, err := db.Query(`SELECT CAST(COALESCE(type, '') AS TEXT), CAST(COALESCE(value, '') AS TEXT) FROM om_settings`)
		if err == nil {
			defer sRows.Close()
			for sRows.Next() {
				var k, v string
				if sRows.Scan(&k, &v) == nil {
					kl := strings.ToLower(strings.TrimSpace(k))
					v = strings.TrimSpace(v)
					if v != "" && (kl == "display_name" || kl == "displayname" || kl == "username" || kl == "user_name" || kl == "myname") {
						if cache.SelfName == "" || kl == "display_name" || kl == "displayname" {
							cache.SelfName = v
						}
					}
				}
			}
		}

		return nil
	})

	// Also load starred message IDs from OMLog.db3 if present
	logDB := filepath.Join(profileDir, "Log", "OMLog.db3")
	if _, statErr := os.Stat(logDB); statErr == nil {
		_ = withDBSnapshot(logDB, "starred", func(db *sql.DB) error {
			rows, qErr := db.Query(`SELECT CAST(COALESCE(message_id, '') AS TEXT) FROM om_starred_messages`)
			if qErr != nil {
				return qErr
			}
			defer rows.Close()
			for rows.Next() {
				var mid string
				if rows.Scan(&mid) == nil && mid != "" {
					cache.StarredIDs[mid] = true
				}
			}
			return nil
		})
	}

	return cache, err
}

func listMonthTablesDesc(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`
		SELECT name FROM sqlite_master
		WHERE type='table' AND name GLOB 'M[0-9][0-9][0-9][0-9][0-9][0-9]'
		ORDER BY name DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil && isValidMonthTable(name) {
			names = append(names, name)
		}
	}
	return names, rows.Err()
}

func isValidMonthTable(name string) bool {
	if len(name) != 7 || name[0] != 'M' {
		return false
	}
	_, err := strconv.Atoi(name[1:])
	return err == nil
}

const selectMessageCols = `
	COALESCE(log_id, 0),
	CAST(COALESCE(created_date, '') AS TEXT),
	CAST(COALESCE(created_time, '') AS TEXT),
	COALESCE(user_id, 0),
	CAST(COALESCE(type, '') AS TEXT),
	CAST(COALESCE(from_name, '') AS TEXT),
	CAST(COALESCE(to_name, '') AS TEXT),
	CAST(COALESCE(message_id, '') AS TEXT),
	CAST(COALESCE(reply_message_id, '') AS TEXT),
	CAST(COALESCE(message, '') AS TEXT),
	CAST(COALESCE(subject, '') AS TEXT),
	CAST(COALESCE(ccname, '') AS TEXT),
	CAST(COALESCE(groupchat_key, '') AS TEXT),
	CAST(COALESCE(is_chatroom, '0') AS TEXT),
	CAST(COALESCE(is_groupchat, '0') AS TEXT),
	CAST(COALESCE(is_announcement, '0') AS TEXT),
	CAST(COALESCE(is_mail, '0') AS TEXT),
	CAST(COALESCE(is_edit, '0') AS TEXT),
	CAST(COALESCE(is_unread, '0') AS TEXT),
	CAST(COALESCE(is_html, '0') AS TEXT),
	CAST(COALESCE(is_file, '0') AS TEXT),
	CAST(COALESCE(is_voicecall, '0') AS TEXT),
	CAST(COALESCE(is_delivered, '0') AS TEXT),
	CAST(COALESCE(is_server_delivered, '0') AS TEXT),
	CAST(COALESCE(seen_date, '') AS TEXT),
	CAST(COALESCE(message_read_date, '') AS TEXT),
	CAST(COALESCE(readusers, '') AS TEXT),
	CAST(COALESCE(is_acknowledgement, '0') AS TEXT),
	CAST(COALESCE(is_acknowledged, '0') AS TEXT),
	CAST(COALESCE(acknowledged_users, '') AS TEXT),
	CAST(COALESCE(reacted_users, '') AS TEXT),
	CAST(COALESCE(is_multiple_ans, '0') AS TEXT),
	CAST(COALESCE(voted_users, '') AS TEXT),
	CAST(COALESCE(file_name, '') AS TEXT),
	CAST(COALESCE(file_path, '') AS TEXT),
	CAST(COALESCE(file_size, '') AS TEXT),
	CAST(COALESCE(file_description, '') AS TEXT),
	CAST(COALESCE(priority, '') AS TEXT)
`

func inferSelfName(msgs []Message, meta *MetadataCache) string {
	if meta != nil && strings.TrimSpace(meta.SelfName) != "" {
		return strings.TrimSpace(meta.SelfName)
	}
	counts := make(map[string]int)
	for _, m := range msgs {
		if m.IsChatroom || m.IsGroupchat {
			continue
		}
		t := strings.ToUpper(strings.TrimSpace(m.Type))
		from := strings.TrimSpace(m.From)
		to := strings.TrimSpace(m.To)
		switch t {
		case "S", "O", "T", "OUT":
			if from != "" {
				counts[from] += 2
			}
		case "R", "I", "F", "IN":
			if to != "" {
				counts[to]++
			}
		}
	}
	bestName := ""
	bestScore := 0
	for name, score := range counts {
		if score > bestScore {
			bestScore = score
			bestName = name
		}
	}
	return bestName
}

// resolveMessages fixes DM owner attribution by prioritizing actual message names
// (from_name / to_name) and checking ServerUserID vs LocalUserID separately so
// contacts never collide across ID namespaces.
func resolveMessages(msgs []Message, meta *MetadataCache, localStarred map[string]bool) {
	selfName := inferSelfName(msgs, meta)

	// Detect whether MYYYYMM.user_id corresponds to om_user_master.server_user_id or om_user_master.user_id.
	serverMatches := 0
	localMatches := 0
	if meta != nil {
		for _, m := range msgs {
			if m.IsChatroom || m.IsGroupchat || m.UserID <= 0 {
				continue
			}
			f := strings.TrimSpace(m.From)
			t := strings.TrimSpace(m.To)
			if c, ok := meta.UsersByServerID[m.UserID]; ok {
				if strings.EqualFold(c.DisplayName, f) || strings.EqualFold(c.DisplayName, t) {
					serverMatches++
				}
			}
			if c, ok := meta.UsersByLocalID[m.UserID]; ok {
				if strings.EqualFold(c.DisplayName, f) || strings.EqualFold(c.DisplayName, t) {
					localMatches++
				}
			}
		}
	}
	preferLocalID := localMatches > serverMatches

	lookupContactByID := func(uid int64) (Contact, bool) {
		if meta == nil || uid <= 0 {
			return Contact{}, false
		}
		if preferLocalID {
			if c, ok := meta.UsersByLocalID[uid]; ok {
				return c, true
			}
			if c, ok := meta.UsersByServerID[uid]; ok {
				return c, true
			}
			return Contact{}, false
		}
		if c, ok := meta.UsersByServerID[uid]; ok {
			return c, true
		}
		if c, ok := meta.UsersByLocalID[uid]; ok {
			return c, true
		}
		return Contact{}, false
	}

	for i := range msgs {
		m := &msgs[i]
		m.From = strings.TrimSpace(m.From)
		m.To = strings.TrimSpace(m.To)

		// 1. Determine outgoing vs incoming accurately
		t := strings.ToUpper(strings.TrimSpace(m.Type))
		switch t {
		case "S", "O", "T", "OUT":
			m.IsOutgoing = true
		case "R", "I", "F", "IN":
			m.IsOutgoing = false
		default:
			if selfName != "" {
				if strings.EqualFold(m.From, selfName) && !strings.EqualFold(m.To, selfName) {
					m.IsOutgoing = true
				} else if strings.EqualFold(m.To, selfName) && !strings.EqualFold(m.From, selfName) {
					m.IsOutgoing = false
				}
			}
		}

		// 2. Resolve Rooms / Group Chats vs Direct Messages
		if m.IsChatroom || m.IsGroupchat || m.GroupChatKey != "" {
			if meta != nil && m.GroupChatKey != "" {
				if room, ok := meta.RoomsByKey[m.GroupChatKey]; ok && room.Name != "" {
					m.Room = room.Name
				}
			}
			if m.Room == "" {
				if m.GroupChatKey != "" {
					m.Room = m.GroupChatKey
				} else if m.To != "" {
					m.Room = m.To
				} else {
					m.Room = "Group Chat"
				}
			}
			if m.From == "" {
				if c, ok := lookupContactByID(m.UserID); ok && c.DisplayName != "" {
					m.From = c.DisplayName
				} else if m.IsOutgoing && selfName != "" {
					m.From = selfName
				} else {
					m.From = "Member"
				}
			}
			keyPart := m.GroupChatKey
			if keyPart == "" {
				keyPart = strings.ToLower(m.Room)
			}
			m.ConvoKey = "room:" + keyPart
		} else {
			// Direct Message: ALWAYS trust explicit from_name / to_name over user_id lookup!
			var peer string
			if m.IsOutgoing {
				if m.To != "" && !strings.EqualFold(m.To, selfName) {
					peer = m.To
				}
			} else {
				if m.From != "" && !strings.EqualFold(m.From, selfName) {
					peer = m.From
				}
			}

			// Fallback to verified ID map only when name column is missing
			var matchedContact Contact
			hasContact := false
			if peer != "" && meta != nil {
				if c, ok := meta.UsersByName[strings.ToLower(peer)]; ok {
					matchedContact = c
					hasContact = true
				}
			}
			if peer == "" {
				if c, ok := lookupContactByID(m.UserID); ok && c.DisplayName != "" {
					peer = c.DisplayName
					matchedContact = c
					hasContact = true
				} else if m.From != "" {
					peer = m.From
				} else if m.To != "" {
					peer = m.To
				} else if m.UserID > 0 {
					peer = fmt.Sprintf("User #%d", m.UserID)
				} else {
					peer = "System"
				}
			}

			m.PeerName = peer
			if hasContact {
				m.PeerGroup = matchedContact.GroupName
				m.PeerStatus = matchedContact.Status
			}

			if m.From == "" {
				if m.IsOutgoing {
					if selfName != "" {
						m.From = selfName
					} else {
						m.From = "You"
					}
				} else {
					m.From = m.PeerName
				}
			}
			m.ConvoKey = "dm:" + strings.ToLower(m.PeerName)
		}

		// 3. Starred status (merge DB starred + local app starred)
		starKey := m.MessageID
		if starKey == "" {
			starKey = fmt.Sprintf("%s:%d", m.Table, m.LogID)
		}
		if (meta != nil && meta.StarredIDs[m.MessageID]) || (localStarred != nil && localStarred[starKey]) {
			m.IsStarred = true
		}
	}
}

func scanMessages(rows *sql.Rows, tableName string) ([]Message, error) {
	var out []Message
	for rows.Next() {
		var (
			m Message
			isChat, isGroup, isAnn, isMail, isEdit, isUnread, isHTML, isFile,
			isVoice, isDeliv, isSrvDeliv, isAck, isAcked, isPoll string
		)
		err := rows.Scan(
			&m.LogID,
			&m.Date,
			&m.Time,
			&m.UserID,
			&m.Type,
			&m.From,
			&m.To,
			&m.MessageID,
			&m.ReplyMessageID,
			&m.Message,
			&m.Subject,
			&m.CCName,
			&m.GroupChatKey,
			&isChat,
			&isGroup,
			&isAnn,
			&isMail,
			&isEdit,
			&isUnread,
			&isHTML,
			&isFile,
			&isVoice,
			&isDeliv,
			&isSrvDeliv,
			&m.SeenDate,
			&m.ReadDate,
			&m.ReadUsers,
			&isAck,
			&isAcked,
			&m.AckUsers,
			&m.ReactedUsers,
			&isPoll,
			&m.VotedUsers,
			&m.FileName,
			&m.FilePath,
			&m.FileSize,
			&m.FileDescription,
			&m.Priority,
		)
		if err != nil {
			return nil, err
		}
		m.Table = tableName
		m.IsChatroom = toBool(isChat)
		m.IsGroupchat = toBool(isGroup)
		m.IsAnnouncement = toBool(isAnn)
		m.IsMail = toBool(isMail)
		m.IsEdit = toBool(isEdit)
		m.IsUnread = toBool(isUnread)
		m.IsHTML = toBool(isHTML)
		m.IsFile = toBool(isFile)
		m.IsVoiceCall = toBool(isVoice)
		m.IsDelivered = toBool(isDeliv)
		m.IsServerDelivered = toBool(isSrvDeliv)
		m.IsAck = toBool(isAck)
		m.IsAcked = toBool(isAcked)
		m.IsPoll = toBool(isPoll)
		out = append(out, m)
	}
	return out, rows.Err()
}

func reverseMessages(list []Message) {
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
}

func fetchInitialMessages(profileDir string, meta *MetadataCache, localStarred map[string]bool, limit int) (string, []string, []Message, error) {
	logDB := filepath.Join(profileDir, "Log", "OMLog.db3")
	var latestTable string
	var allTables []string
	var messages []Message

	err := withDBSnapshot(logDB, "log", func(db *sql.DB) error {
		tables, err := listMonthTablesDesc(db)
		if err != nil {
			return err
		}
		if len(tables) == 0 {
			return fmt.Errorf("no monthly message tables found in OMLog.db3")
		}
		allTables = tables
		latestTable = tables[0]

		var collected []Message
		remaining := limit
		for _, tbl := range tables {
			if remaining <= 0 {
				break
			}
			query := fmt.Sprintf(`SELECT %s FROM "%s" ORDER BY log_id DESC LIMIT ?`, selectMessageCols, tbl)
			rows, qErr := db.Query(query, remaining)
			if qErr != nil {
				continue
			}
			chunk, sErr := scanMessages(rows, tbl)
			rows.Close()
			if sErr != nil {
				continue
			}
			collected = append(collected, chunk...)
			remaining -= len(chunk)
		}
		reverseMessages(collected)
		resolveMessages(collected, meta, localStarred)
		messages = collected
		return nil
	})
	return latestTable, allTables, messages, err
}

func fetchMonthTable(profileDir, tableName string, meta *MetadataCache, localStarred map[string]bool) ([]Message, error) {
	if !isValidMonthTable(tableName) {
		return nil, fmt.Errorf("invalid month table: %s", tableName)
	}
	logDB := filepath.Join(profileDir, "Log", "OMLog.db3")
	var messages []Message
	err := withDBSnapshot(logDB, "archive", func(db *sql.DB) error {
		query := fmt.Sprintf(`SELECT %s FROM "%s" ORDER BY log_id ASC`, selectMessageCols, tableName)
		rows, err := db.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		list, err := scanMessages(rows, tableName)
		if err != nil {
			return err
		}
		resolveMessages(list, meta, localStarred)
		messages = list
		return nil
	})
	return messages, err
}

func fetchNewMessages(profileDir, currentTable string, lastLogID int64, meta *MetadataCache, localStarred map[string]bool) (string, []Message, error) {
	logDB := filepath.Join(profileDir, "Log", "OMLog.db3")
	var activeTable string
	var messages []Message

	err := withDBSnapshot(logDB, "log", func(db *sql.DB) error {
		tables, err := listMonthTablesDesc(db)
		if err != nil {
			return err
		}
		if len(tables) == 0 {
			return nil
		}
		activeTable = tables[0]

		cursor := lastLogID
		if activeTable != currentTable {
			cursor = 0
		}

		query := fmt.Sprintf(`SELECT %s FROM "%s" WHERE log_id > ? ORDER BY log_id ASC`, selectMessageCols, activeTable)
		rows, err := db.Query(query, cursor)
		if err != nil {
			return err
		}
		defer rows.Close()

		list, err := scanMessages(rows, activeTable)
		if err != nil {
			return err
		}
		resolveMessages(list, meta, localStarred)
		messages = list
		return nil
	})
	return activeTable, messages, err
}

func fileFingerprint(profileDir string) string {
	logDB := filepath.Join(profileDir, "Log", "OMLog.db3")
	var b strings.Builder
	for _, suffix := range []string{"", "-wal"} {
		info, err := os.Stat(logDB + suffix)
		if err == nil {
			fmt.Fprintf(&b, "%s:%d:%d|", suffix, info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}
