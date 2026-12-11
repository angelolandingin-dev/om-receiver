> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.7`.

### Room display photos

- **Shown everywhere**: group photos now render in the conversation list, recent tabs, chat header, and inspector. Missing photos download automatically at login (cmd 115), and files live in the shared `Chatroom` folders next to official's copies.
- **Live updates**: when someone changes a group photo, the server broadcast (cmd 114) updates Outpost immediately.
- **Change photo**: the room inspector gains a "Change photo" button. The upload mirrors official (cmd 114 broadcast to all participants), so members on official clients see the new photo too.

### Group seen engine

- **Seen by list**: room messages now show who has read them. Receipts are recorded in a separate append-only `outpost_seen.db3` beside the official databases, so official OMLog tables are never written with reader lists.
- **Survives restarts**: readers recorded while a message was not loaded still appear when the room is opened later. Live receipts update the open conversation instantly.

### Compatibility

- Older profile databases without the `om_chatroom.photo_key` column still load rooms normally.
