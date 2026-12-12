> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.8`.

### Full wire sweep, pass 2

This build comes from a second full audit: four passes over content encoding, send/receive semantics and timing, server-version and remote-server branches, and DB persistence round-trips.

- **Encoding parity**: chat, edit, file captions, star bodies, pins, and reply envelopes now pre-escape `<`/`>` exactly as official does before XML serialization. Plain text containing markup no longer breaks quote bars or bubbles in the official client. Quoted text and entities render as text in Outpost too.
- **Server version**: the login-success settings string is now parsed (version, save-log-on-server, mobile-online display, IP-range, network id) and the server version is persisted. Read-state sync picks cmd 89 on servers above 1.5.0, cmd 74 otherwise.
- **cmd 74/89 parsing fixed**: acknowledgement table index, read-message id field, and per-entry table routing.
- **Remote servers**: `remoteserver`/`rsid` now threaded through chat, edit, delete, typing, buzz, reaction, pin, ack, room delete, and room photo downloads (cmd 115 grouped per remote server, cmd 114 keeps rsid). Remote member `jid||display` names are preserved instead of truncated to numeric ids, and incoming messages persist `remoteserver_id`.
- **Unread persistence**: incoming live messages now store `is_unread`, and message `priority` is written instead of dropped.
- **Vote tallies**: vote stanzas are parsed into `voted_users` on the target row instead of falling through as blank messages.
- **vCard**: requests now include GENDER/USERNAME/HOSTNAME/HOSTIP, and our own result includes ROLE.

### Known remaining gaps

Manual two-step acknowledgement (the `<acknowledge/>` request plus `sack="1"` reply), unread badge seeding from the DB on startup, drafts, chatroom mute sync (cmd 86), last-seen room users (cmd 126), several `om_settings` sync cursors, offline resend queue coverage and resync ordering, and the previously deferred subsystems: calls/remote desktop, Drive, plugins, client-settings sync (cmd 143), custom groups, file re-request (cmd 66/67), vote casting UI, custom emoji list, seal/OTR, device info/leaves, IP-range UI, users-as-file. Group "Seen by" remains parked: the server does not relay displayed receipts for room messages.
