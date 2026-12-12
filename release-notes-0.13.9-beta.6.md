> Prerelease. Stable remains v0.13.8.

## @mentions in groups now match the official engine

- Mention IDs are computed the way the official client does it: the body is tokenized (`@name` or `@"quoted name"`) and whole tokens are matched against display names. The old substring matching could notify the wrong person (for example `@Marcos` matching `Marc`).
- The `croomname` attribute is now sent only together with a non-empty `atnotification`, like official.
- Forwarded messages now carry mention IDs computed from the forward note.
- The composer picker inserts multi-word names in the quoted form (`@"Marc Christian"`), which is the form the official client tokenizes and highlights.
- Mentioned names are highlighted in message bubbles and clickable (opens that person's conversation), matching official's `mention-user` rendering.
- `@all` / `@everyone` remain an Outpost extension: they expand to all room members. The official client has no such token.

Everything else is unchanged from v0.13.9-beta.5.
