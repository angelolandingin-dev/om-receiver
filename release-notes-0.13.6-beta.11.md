> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.5`.

### Group Seen-By and Typing in Outpost

- **Seen-by (`readusers`)**: Room receipts reach the room as `from="12@a/om"`, not as `from="room@conference.local/Nick"`, so Outpost's old parse read the text after the last slash and labeled every reader `om`. Receipts and reactions now resolve that uid to the member's name, and the readers list is written back to `readusers` on the message row, so the `Seen by …` line is still there after Outpost restarts. Output Messenger leaves that column empty and asks the server when you open the popover, so keeping it filled is Outpost's job. Direct-message receipts are unchanged.
- **Typing indicator**: The bar tracked one sender with a single global timer. It now tracks each conversation separately and renders `X is typing…`, `X and Y are typing…`, or `X, Y and N more are typing…`, falling back to `Someone is typing…` only when the stanza carries no name. It clears 5 seconds after the last typing signal.
