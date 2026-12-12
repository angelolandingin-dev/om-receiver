> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.8`.

### Pins now apply live

- **DM pins**: receiving now follows official's order (live single-pin relay first, login sync list second). A live relay carrying a `syncdate` attribute was previously swallowed by the sync-list branch and dropped, so pins from other clients only appeared after a restart. Room pins key off the conference JID in the relay, with the same live application. Pin stanzas are traced (`PINRX`/`PINAPP` lines in `file_rx.log`) for diagnosis.
- **Pin banner date**: the banner now reads official's `MessageDate` field, so pinned-message jump targets work for pins set in the official client.

Known limits unchanged: group "Seen by" lists (server does not relay displayed receipts for room messages).
