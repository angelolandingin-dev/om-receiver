> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.7`.

### Room typing fixed

- **One person, one entry**: room typers now canonicalize to a stable sender id instead of the display string. The same person arriving as a resolved name, a numeric id, or an unnamed stanza no longer stacks up as two or three typers.
- **No phantom “Someone”**: unnamed room typing events (including self echoes) are dropped instead of rendering.
- **Expiry**: stale typers prune on every event and on per-conversation timers, including while other people keep typing.

### Diagnostics

- Incoming receipts now log their stage to `file_rx.log` (stanza arrival, app handling, message match) while group seen behavior is investigated.
