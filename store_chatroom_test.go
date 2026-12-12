package main

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// An empty group created in Outpost must persist to OM.db3 like an
// official-created room, or it vanishes on the next reload (rooms load
// only from om_chatroom).
func TestInsertOMDBChatRoomPersistsEmptyGroup(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "OM.db3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE om_chatroom (
			chatroom_id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
			chatroom_name NVARCHAR(50), chatroom_key NVARCHAR(50),
			chatroom_new_name NVARCHAR(100), photo_key NVARCHAR(100),
			chatroom_new_key NVARCHAR(100), admin_only_chat BOOLEAN,
			is_active BOOLEAN, pin_message NTEXT)`,
		`CREATE TABLE om_chatroom_user (
			chatroom_user_id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
			chatroom_id INTEGER, server_user_id INTEGER, role text,
			is_active BOOLEAN, user_display_name NVARCHAR(50))`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	room := Chatroom{
		Key:      "a_20261212090000@conference.100.110.197.61",
		NewKey:   "a_20261212090000@conference.100.110.197.61",
		Name:     "Empty Group",
		IsActive: true,
		Members: []ChatroomMember{
			{ServerUserID: 87, DisplayName: "Owner", Role: "O", IsActive: true},
			{ServerUserID: 101, DisplayName: "Member", Role: "M", IsActive: true},
		},
	}
	id := insertOMDBChatRoom(dir, room)
	if id == 0 {
		t.Fatal("insert returned 0 id")
	}

	meta, err := loadMetadataSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Chatrooms) != 1 {
		t.Fatalf("loaded %d rooms, want 1", len(meta.Chatrooms))
	}
	got := meta.Chatrooms[0]
	if got.Name != "Empty Group" || !got.IsActive || got.ChatroomID != id {
		t.Fatalf("room = %+v", got)
	}
	if len(got.Members) != 2 || got.Members[1].ServerUserID != 101 {
		t.Fatalf("members = %+v", got.Members)
	}

	// Re-inserting the same key (invite/cmd44 path) must not duplicate the
	// row, must reactivate it, and must not clobber the stored name.
	db2, _ := sql.Open("sqlite", filepath.Join(dir, "OM.db3"))
	_, _ = db2.Exec(`UPDATE om_chatroom SET is_active = 0`)
	db2.Close()
	again := room
	again.Name = "Group with Someone"
	again.Members = nil
	if id2 := insertOMDBChatRoom(dir, again); id2 != id {
		t.Fatalf("re-insert id = %d, want %d", id2, id)
	}
	meta, _ = loadMetadataSnapshot(dir)
	if len(meta.Chatrooms) != 1 || meta.Chatrooms[0].Name != "Empty Group" || !meta.Chatrooms[0].IsActive {
		t.Fatalf("after re-insert: %+v", meta.Chatrooms)
	}
	if len(meta.Chatrooms[0].Members) != 2 {
		t.Fatalf("members clobbered by empty re-insert: %+v", meta.Chatrooms[0].Members)
	}
}
