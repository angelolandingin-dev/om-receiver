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

### File receive from the official client

- **Receiver token**: receiving presents the official ten-field relay token (`hash||to||displayname||from||text||orgname||newHash||chatroomBit||encKey||messageID`), matching `FileTransfer.NextSocksConnection`.
- **Discovered relay candidate**: receiving always queues the discovered streamer relay, matching official `HandleStreamHost`. Official senders often offer only their direct LAN host, and group fanout offers none. Both cases now reach the relay instead of timing out on direct dials.
- **Zero-host routing**: bytestream offers with no streamhost children reach the receiver. Group fanout carries none, and the discovered relay candidate supplies the route.
- **Group response**: streamhost-used replies for room files include `newhash`. Online accepts echo the session `sid` when present.

### Diagnostics

- File receive and send paths log to `file_rx.log` in the Outpost data folder, including IQ entry lines and per-host dial failures. Group wire stanzas continue to log to `group_wire.log`.
