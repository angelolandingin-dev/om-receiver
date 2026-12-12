> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.8`.

### Reply quotes render correctly in the official client

- **Escaped envelope text**: Outpost now escapes `<` and `>` in reply envelope text exactly as official does. Previously the quoted message text was sent raw from the shared database HTML, which official injected into its quote bar and broke the layout (overlapping or truncated quote blocks). Replies sent from Outpost now display correctly in official group chats. Outpost also unescapes envelope text when rendering, so official-sent replies display as text.

### Content-encoding audit pass

- A follow-up sweep compared text encoding (not just stanza structure) across presence personal messages, emoji, pin payloads, and stanza escaping. Presence, emoji (wire form is unicode), pins, and stanza escaping all match official; no further changes were needed there.

Known limits unchanged: group "Seen by" lists (server does not relay displayed receipts for room messages); calls/remote desktop, Drive, plugins, and client-settings sync remain unimplemented subsystems.
