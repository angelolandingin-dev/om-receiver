package main

import (
	"strings"
	"testing"
)

// The room relays typing with from rewritten to the bare room JID, so the sender
// has to travel in fu/fromname or receivers cannot name the typist.
func TestRoomTypingStanzaCarriesSender(t *testing.T) {
	c := &XMPPClient{myJID: "87@a/om", selfName: "Mark Angelo Landingin"}

	s := c.roomTypingStanza("room@conference.host")

	for _, want := range []string{
		"type='groupchat'",
		"chatroom='1'",
		"fu='87'",
		"fromname='Mark Angelo Landingin'",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("typing stanza missing %s:\n%s", want, s)
		}
	}
}

// A nickname with a slash would split the stanza's own attribute quoting.
func TestRoomTypingStanzaSanitisesNick(t *testing.T) {
	c := &XMPPClient{myJID: "87@a/om", selfName: "Mark / Angelo"}

	s := c.roomTypingStanza("room@conference.host")

	if !strings.Contains(s, "fromname='Mark   Angelo'") {
		t.Fatalf("nick not sanitised:\n%s", s)
	}
}
