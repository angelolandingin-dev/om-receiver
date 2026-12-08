package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

type LocalHistoryStore struct {
	mu sync.Mutex
	db *sql.DB
}

func openLocalHistoryStore() *LocalHistoryStore {
	dir := filepath.Dir(configFilePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	dbPath := filepath.Join(dir, "history.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil
	}
	db.SetMaxOpenConns(1)
	_, _ = db.Exec(`PRAGMA journal_mode=WAL;`)
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS outpost_messages (
			msg_key    TEXT PRIMARY KEY,
			message_id TEXT,
			sort_ts    TEXT,
			payload    TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_outpost_msgid ON outpost_messages(message_id);
		CREATE INDEX IF NOT EXISTS idx_outpost_sort ON outpost_messages(sort_ts);
	`)
	if err != nil {
		_ = db.Close()
		return nil
	}
	return &LocalHistoryStore{db: db}
}

func (s *LocalHistoryStore) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
}

func localMsgKey(m Message) string {
	if strings.TrimSpace(m.MessageID) != "" {
		return "id:" + strings.TrimSpace(m.MessageID)
	}
	return fmt.Sprintf("log:%s:%d", m.Table, m.LogID)
}

func (s *LocalHistoryStore) UpsertMessage(m Message) {
	if s == nil {
		return
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return
	}
	key := localMsgKey(m)
	sortTS := strings.TrimSpace(m.Date) + " " + strings.TrimSpace(m.Time)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return
	}
	_, _ = s.db.Exec(
		`INSERT INTO outpost_messages (msg_key, message_id, sort_ts, payload)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(msg_key) DO UPDATE SET
		   message_id = excluded.message_id,
		   sort_ts = excluded.sort_ts,
		   payload = excluded.payload`,
		key, strings.TrimSpace(m.MessageID), sortTS, string(raw),
	)
}

func (s *LocalHistoryStore) LoadAll() []Message {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT payload FROM outpost_messages ORDER BY sort_ts ASC`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []Message
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var m Message
			if json.Unmarshal([]byte(raw), &m) == nil {
				m.SeenDate = cleanSeenDate(m.SeenDate)
				m.MessageReadDate = cleanSeenDate(m.MessageReadDate)
				out = append(out, m)
			}
		}
	}
	return out
}

func mergeMessages(omMsgs []Message, localMsgs []Message) []Message {
	if len(localMsgs) == 0 {
		return omMsgs
	}
	out := make([]Message, 0, len(omMsgs)+len(localMsgs))
	byID := make(map[string]int, len(omMsgs)+len(localMsgs))
	byFileKey := make(map[string]int, len(omMsgs))
	fileKeyOf := func(m Message) string {
		if !m.IsFile || strings.TrimSpace(m.FileName) == "" {
			return ""
		}
		side := "R"
		if m.IsOutgoing || m.Type == "S" {
			side = "S"
		}
		return strings.ToLower(m.ConvoKey + "|" + side + "|" + m.Date + "|" + strings.TrimSpace(m.FileName))
	}
	for _, m := range omMsgs {
		idx := len(out)
		out = append(out, m)
		if id := strings.TrimSpace(m.MessageID); id != "" {
			byID[id] = idx
		}
		if fk := fileKeyOf(m); fk != "" {
			byFileKey[fk] = idx
		}
	}
	mergeInto := func(dst *Message, lm Message) {
		// LocalDB holds the latest Outpost-side reactions, receipts & local file path
		if lm.ReactedUsers != dst.ReactedUsers {
			dst.ReactedUsers = lm.ReactedUsers
		}
		if lm.IsDelivered {
			dst.IsDelivered = true
		}
		if lm.IsServerDelivered {
			dst.IsServerDelivered = true
		}
		if cleanSeenDate(lm.SeenDate) != "" && cleanSeenDate(dst.SeenDate) == "" {
			dst.SeenDate = cleanSeenDate(lm.SeenDate)
		}
		if cleanSeenDate(lm.MessageReadDate) != "" && cleanSeenDate(dst.MessageReadDate) == "" {
			dst.MessageReadDate = cleanSeenDate(lm.MessageReadDate)
		}
		if !lm.IsUnread {
			dst.IsUnread = false
		}
		if lm.FilePath != "" && dst.FilePath == "" {
			dst.FilePath = lm.FilePath
		}
		if lm.FileSize != "" && dst.FileSize == "" {
			dst.FileSize = lm.FileSize
		}
		if lm.FileMode != "" && dst.FileMode == "" {
			dst.FileMode = lm.FileMode
		}
	}
	for _, lm := range localMsgs {
		id := strings.TrimSpace(lm.MessageID)
		if id != "" {
			if idx, exists := byID[id]; exists {
				mergeInto(&out[idx], lm)
				continue
			}
		}
		if fk := fileKeyOf(lm); fk != "" {
			if idx, exists := byFileKey[fk]; exists {
				mergeInto(&out[idx], lm)
				continue
			}
			byFileKey[fk] = len(out)
		}
		if id != "" {
			byID[id] = len(out)
		}
		out = append(out, lm)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a := out[i].Date + " " + out[i].Time
		b := out[j].Date + " " + out[j].Time
		return a < b
	})
	return out
}
