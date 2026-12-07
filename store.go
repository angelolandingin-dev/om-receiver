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

type Message struct {
	Table          string `json:"table"`
	LogID          int64  `json:"logId"`
	Date           string `json:"date"`
	Time           string `json:"time"`
	UserID         int64  `json:"userId"`
	Type           string `json:"type"`
	From           string `json:"from"`
	To             string `json:"to"`
	PeerName       string `json:"peerName"`
	PeerGroup      string `json:"peerGroup"`
	IsOutgoing     bool   `json:"isOutgoing"`
	Room           string `json:"room"`
	GroupChatKey   string `json:"groupChatKey"`
	MessageID      string `json:"messageId"`
	ReplyMessageID string `json:"replyMessageId"`
	Message        string `json:"message"`
	Subject        string `json:"subject"`
	IsChatroom     bool   `json:"isChatroom"`
	IsGroupchat    bool   `json:"isGroupchat"`
	IsAnnouncement bool   `json:"isAnnouncement"`
	IsEdit         bool   `json:"isEdit"`
	IsUnread       bool   `json:"isUnread"`
	IsHTML         bool   `json:"isHtml"`
	IsFile         bool   `json:"isFile"`
	FileName       string `json:"fileName"`
	FilePath       string `json:"filePath"`
	Priority       string `json:"priority"`
}

type UserMeta struct {
	UserID      int64
	ServerID    int64
	DisplayName string
	GroupName   string
}

type MetadataCache struct {
	UsersByID  map[int64]UserMeta
	RoomsByKey map[string]string
}

func newMetadataCache() *MetadataCache {
	return &MetadataCache{
		UsersByID:  make(map[int64]UserMeta),
		RoomsByKey: make(map[string]string),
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

func loadMetadataSnapshot(profileDir string) (*MetadataCache, error) {
	cache := newMetadataCache()
	mainDB := filepath.Join(profileDir, "OM.db3")
	if _, err := os.Stat(mainDB); err != nil {
		return cache, err
	}

	err := withDBSnapshot(mainDB, "main", func(db *sql.DB) error {
		rows, err := db.Query(`
			SELECT
				COALESCE(user_id, 0),
				COALESCE(server_user_id, 0),
				COALESCE(display_name, ''),
				COALESCE(new_group_name, COALESCE(group_name, ''))
			FROM om_user_master
		`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var u UserMeta
				if scanErr := rows.Scan(&u.UserID, &u.ServerID, &u.DisplayName, &u.GroupName); scanErr == nil {
					if u.UserID > 0 {
						cache.UsersByID[u.UserID] = u
					}
					if u.ServerID > 0 {
						cache.UsersByID[u.ServerID] = u
					}
				}
			}
		}

		roomRows, err := db.Query(`
			SELECT
				COALESCE(chatroom_key, ''),
				COALESCE(chatroom_new_key, ''),
				COALESCE(chatroom_name, ''),
				COALESCE(chatroom_new_name, '')
			FROM om_chatroom
		`)
		if err == nil {
			defer roomRows.Close()
			for roomRows.Next() {
				var key, newKey, name, newName string
				if scanErr := roomRows.Scan(&key, &newKey, &name, &newName); scanErr == nil {
					display := strings.TrimSpace(newName)
					if display == "" {
						display = strings.TrimSpace(name)
					}
					if display == "" {
						display = key
					}
					if key != "" {
						cache.RoomsByKey[key] = display
					}
					if newKey != "" {
						cache.RoomsByKey[newKey] = display
					}
				}
			}
		}
		return nil
	})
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

func toBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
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
	CAST(COALESCE(groupchat_key, '') AS TEXT),
	CAST(COALESCE(is_chatroom, '0') AS TEXT),
	CAST(COALESCE(is_groupchat, '0') AS TEXT),
	CAST(COALESCE(is_announcement, '0') AS TEXT),
	CAST(COALESCE(is_edit, '0') AS TEXT),
	CAST(COALESCE(is_unread, '0') AS TEXT),
	CAST(COALESCE(is_html, '0') AS TEXT),
	CAST(COALESCE(is_file, '0') AS TEXT),
	CAST(COALESCE(file_name, '') AS TEXT),
	CAST(COALESCE(file_path, '') AS TEXT),
	CAST(COALESCE(priority, '') AS TEXT)
`

func detectOutgoing(m *Message) bool {
	t := strings.ToUpper(strings.TrimSpace(m.Type))
	switch t {
	case "S", "O", "T", "OUT":
		return true
	case "R", "I", "F", "IN":
		return false
	}
	// Fallback: in 1-on-1 DMs, if to_name matches the conversation peer and from_name does not,
	// the message was sent by the local user.
	if !m.IsChatroom && !m.IsGroupchat && m.PeerName != "" {
		if strings.EqualFold(strings.TrimSpace(m.To), strings.TrimSpace(m.PeerName)) &&
			!strings.EqualFold(strings.TrimSpace(m.From), strings.TrimSpace(m.PeerName)) {
			return true
		}
	}
	return false
}

func scanMessages(rows *sql.Rows, tableName string, meta *MetadataCache) ([]Message, error) {
	var out []Message
	for rows.Next() {
		var (
			m                                                        Message
			isChat, isGroup, isAnn, isEdit, isUnread, isHTML, isFile string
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
			&m.GroupChatKey,
			&isChat,
			&isGroup,
			&isAnn,
			&isEdit,
			&isUnread,
			&isHTML,
			&isFile,
			&m.FileName,
			&m.FilePath,
			&m.Priority,
		)
		if err != nil {
			return nil, err
		}
		m.Table = tableName
		m.IsChatroom = toBool(isChat)
		m.IsGroupchat = toBool(isGroup)
		m.IsAnnouncement = toBool(isAnn)
		m.IsEdit = toBool(isEdit)
		m.IsUnread = toBool(isUnread)
		m.IsHTML = toBool(isHTML)
		m.IsFile = toBool(isFile)

		if meta != nil {
			if u, ok := meta.UsersByID[m.UserID]; ok {
				m.PeerName = strings.TrimSpace(u.DisplayName)
				m.PeerGroup = strings.TrimSpace(u.GroupName)
			}
			if strings.TrimSpace(m.From) == "" {
				if m.PeerName != "" {
					m.From = m.PeerName
				} else if m.UserID > 0 {
					m.From = fmt.Sprintf("User #%d", m.UserID)
				} else {
					m.From = "System"
				}
			}
			if m.GroupChatKey != "" {
				if roomName, ok := meta.RoomsByKey[m.GroupChatKey]; ok && roomName != "" {
					m.Room = roomName
				} else {
					m.Room = m.GroupChatKey
				}
			}
		} else if strings.TrimSpace(m.From) == "" {
			m.From = fmt.Sprintf("User #%d", m.UserID)
		}

		m.IsOutgoing = detectOutgoing(&m)
		if m.PeerName == "" && !m.IsChatroom && !m.IsGroupchat {
			if m.IsOutgoing && strings.TrimSpace(m.To) != "" {
				m.PeerName = strings.TrimSpace(m.To)
			} else {
				m.PeerName = strings.TrimSpace(m.From)
			}
		}

		out = append(out, m)
	}
	return out, rows.Err()
}

func reverseMessages(list []Message) {
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
}

func fetchInitialMessages(profileDir string, meta *MetadataCache, limit int) (string, []Message, error) {
	logDB := filepath.Join(profileDir, "Log", "OMLog.db3")
	var latestTable string
	var messages []Message

	err := withDBSnapshot(logDB, "log", func(db *sql.DB) error {
		tables, err := listMonthTablesDesc(db)
		if err != nil {
			return err
		}
		if len(tables) == 0 {
			return fmt.Errorf("no monthly message tables found in OMLog.db3")
		}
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
			chunk, sErr := scanMessages(rows, tbl, meta)
			rows.Close()
			if sErr != nil {
				continue
			}
			collected = append(collected, chunk...)
			remaining -= len(chunk)
			// Usually 1 or 2 months is plenty for initial load
			if len(collected) >= 200 {
				break
			}
		}
		reverseMessages(collected)
		messages = collected
		return nil
	})
	return latestTable, messages, err
}

func fetchNewMessages(profileDir, currentTable string, lastLogID int64, meta *MetadataCache) (string, []Message, error) {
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

		list, err := scanMessages(rows, activeTable, meta)
		if err != nil {
			return err
		}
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
