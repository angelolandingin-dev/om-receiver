### Room display photos

- **Shown everywhere**: group photos render in the conversation list, recent tabs, chat header, and inspector. Missing photos download automatically at login, and files live in the shared `Chatroom` folders next to official's copies.
- **Server keys at login**: Outpost sends the cmd 44 room list sync at login, as official does. The reply carries each room's current photo key, so photos set on other clients download even when the local database never learned the key. Photos removed on the server are cleared locally too.
- **Live updates**: when someone changes a group photo, the server broadcast updates Outpost immediately.
- **Edit Chat Room dialog**: "Edit Group…" in the inspector, conversation right-click menu, and chat header menu opens a dialog mirroring official: group photo with change, remove, and instant picked-photo preview, name, searchable available/selected user lists, "Only Admin can send messages" and "Allow users to leave room" toggles. Save submits the same muc#owner form official sends, preserving member roles and keeping the owner.

### Pins, receipts, reactions

- **DM pin sync**: the server never broadcasts DM pins to recipients live, so Outpost now catches up with a login sync. Pins sent from official appear after relogin.
- **Buzz fix**: buzz timestamps use the correct date field.
- **Group receipts and reactors**: group delivery receipts render live, and hovering a reaction in a group shows who reacted.

### Room typing

- **One person, one entry**: room typers canonicalize to a stable sender id instead of the display string. The same person arriving as a resolved name, a numeric id, or an unnamed stanza no longer stacks up as two or three typers, and self echoes no longer render. Stale typers prune on per-conversation timers.

### Compatibility

- Older profile databases without the `om_chatroom.photo_key` column still load rooms normally.

### Known limits

- Group "Seen by" lists are not available: the server does not relay displayed receipts for room messages to other clients.
- "Allow users to leave room" is not stored locally yet, so the Edit dialog always opens with it on.
