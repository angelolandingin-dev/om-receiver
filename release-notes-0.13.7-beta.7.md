> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.6`.

### File receive from the official client fixed

- **Receiver token**: receiving now presents the official ten-field relay token (`hash||to||displayname||from||text||orgname||newHash||chatroomBit||encKey||messageID`), matching `FileTransfer.NextSocksConnection`. The hash-only form paired with Outpost senders but not with official senders.
- **Group response**: streamhost-used replies for room files now include `newhash`.
- **Diagnostics**: incoming SI and bytestream offers log at IQ entry in `file_rx.log`, including internal-transfer drops.
