> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.6`.

### Image viewer

- **Rotation fits the window**: quarter turns used to push the picture out of the stage, because the image was sized with percentages and the layout box stayed sideways after the transform. The viewer now measures the stage and the source pixels, sizes the picture in pixels, and swaps the measured width and height for a quarter turn, so 90° and 270° land inside the stage like 0° and 180° do. Zooming out of a turned picture no longer needs a second rotate to recover.
- **Reset control**: a reset button in the viewer bar restores rotation, flips, zoom and pan in one click. Rotating or flipping also drops a drag offset, so a turned picture is centred instead of parked where it was dragged.
- **Fixed stage height**: the stage no longer takes its height from the picture, which is what made a refit chase its own shrinking box.

### Group chat

- **Mentions jump to the chat**: a buzz now opens the conversation that buzzed, the way Output Messenger does, instead of only popping the window. Muted chats still neither sound nor take over the window.
- **Room info panel**: the action row is a three-column grid, so pin, mute, search, rename, invite, leave and delete sit in two tidy rows instead of wrapping unevenly. Leave and delete moved to their own row below a divider, and the tabs no longer wrap or clip. "Add people" reads "Invite" so it stops truncating.

### Fixes

- **Version label**: local builds reported `v0.10.1` because the version only came from the linker. It now falls back to the `VERSION` file, so a build without `-ldflags` shows the real version. Release builds still take the tag.
