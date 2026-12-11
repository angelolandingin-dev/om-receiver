> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.7`.

### Fixes since 0.13.7

- **DM pin receive**: DM pins now sync on login. The server never broadcasts DM pins to recipients live; it persists them and answers a `mode='GET'` sync at sign-in, matching the official client.
- **Group read receipts**: live “Seen by …” updates now render immediately on fresh group bubbles.
- **Group react names**: reactor names in rooms resolve through the sender id stamped by the server to display names. Receipt reader names use the same resolution.
- **Buzz**: sends now carry the `dt` stamp from the standard send path.
