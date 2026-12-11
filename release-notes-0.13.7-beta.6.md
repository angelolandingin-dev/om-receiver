> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.6`.

### Protocol parity with the official client

Full reverse-engineering audit against the official client and server. Sending now matches official stanza shapes so actions reflect live in both clients.

- **Login**: STARTTLS before auth with server certificate handling, session bind wait.
- **Forward**: official JsonMessage envelope with `rid='1'` for text and files. Forwarded text renders under a forwarded header in the official client.
- **Pin**: DM pins use `cmd='151'` with UTC message date. Room pins stay on `cmd='142'`.
- **Files**: room file offers carry `chatroom` and `chatroomkey` on the offer. Fixed a duplicate `indx` attribute from the parity bisect that made room offers malformed and silently dropped by the server.
- **Presence**: priority and idle/away states now map to official show values.
- **Receipts**: read acknowledgements batched per table, comma-joined, as the official client sends them.
- **Delete**: admin delete flag when removing another user's message with manager rights.
- **Typing**: `x:event` fields on typing stanzas.
- **Rooms**: MUC join attributes plus room config fetch on join.

### Diagnostics

- File receive and send paths now log to `file_rx.log` in the Outpost data folder. Group wire stanzas continue to log to `group_wire.log`.
