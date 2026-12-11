> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.6`.

### File receive from the official client fixed

- **Discovered relay candidate**: receiving now always queues the discovered streamer relay, matching official `HandleStreamHost`. Official senders often offer only their direct LAN host, and group fanout offers none. Both cases now reach the relay instead of timing out on direct dials.
- **Diagnostics**: per-host dial and greeting failures log to `file_rx.log`, plus a line when the relay candidate is synthesized.
