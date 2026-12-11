> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.6`.

### Group Chat

- **Typing names in rooms**: Outpost's room typing stanza carried no sender, and the server rewrites `from` to the bare room JID before relaying. A relayed Outpost typist therefore arrived with nothing to name it, so every typing bar — Outpost's and Output Messenger's — fell back to "Someone is typing" while Output Messenger typists showed their names. Room typing now carries `fu` and `fromname` the way Output Messenger's does, which is what the name lookup reads. The wire log from a live room shows the difference: `fromname='Mark Angelo Landingin' fu='87' mt='5'` for Output Messenger, bare `mt='5'` for Outpost before this build.
- **Self-typing**: The echo of your own room typing now resolves to your name and is dropped by the existing self check, instead of relying on a 500 ms timer to hide it.

### Release tooling

- The stanza-shape probe that produced the wire-log evidence above is kept behind the `probe` build tag, so it never ships, and the room typing stanza has its own unit test.
