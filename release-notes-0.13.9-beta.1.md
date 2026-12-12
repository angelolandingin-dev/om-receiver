> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.8`.

### Empty groups now appear and persist

- **Created groups show up**: a group created with no messages yet now appears in the Messages list right away, and stays there after restart. Outpost writes the `om_chatroom` row and member rows the same way official does; previously the room existed only in memory and vanished on reload.
- **Groups created in official show up too**: the cmd 44 login sync now registers rooms the server knows but the local database does not (for example an empty group created in the official client). cmd 44 carries no name or members, so such a room shows its key local part as the title until an invite or message names it.

### "Allow users to leave room" is stored and synced

- **Real value in the dialog**: the toggle now reads and writes the `leave_room` column official uses, instead of always opening on. When it is off, the Leave group button is hidden, matching official hiding its Leave menu item.
- **Live both ways**: edits made in the official client now apply in Outpost as they arrive (Outpost handles the relayed muc#owner roomconfig IQ official clients already process), and edits made in Outpost apply in official. Rename and invite submits now carry the room's current flag values instead of sending a bare form that made other clients reset both flags to defaults.

### Known limits

- Group "Seen by" remains parked: the server does not relay displayed receipts for room messages to other clients.
- DM pin changes are not live (the server never broadcasts them); pins from official appear after relogin. Empty groups sort last in Messages until their first message, same as any conversation with no last message.
