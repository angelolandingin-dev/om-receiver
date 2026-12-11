> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.6`.

### Image Editor

- **Edit before sending**: The attach chip in the composer now has an edit button that opens an editor over the queued file, so cropping a screenshot no longer means saving it somewhere and attaching it again. Saving replaces the queued attachment; cancelling leaves the original untouched. The button appears on queued images, whether they were picked, pasted, or dropped.
- **Tools**: crop with a rule-of-thirds grid and the selection pinned to the picture, rotate in 90° steps, mirror and flip, fine straighten by ±20°, zoom, undo and reset. Undoing steps back out of each applied change.
- **Output**: the input format is kept (JPEG in, JPEG out at quality 0.85; PNG stays PNG), the long edge is capped at 4096 px, and EXIF orientation is applied before drawing, so a portrait photo from a phone does not land sideways.

### Image Viewer

- **Zoom, rotate and flip in the chat**: Clicking an image in a conversation used to open the browser's raw picture. It now opens Outpost's own viewer with wheel zoom around the cursor, drag to pan when zoomed, rotate in 90° steps and mirror or flip, plus `R` / `H` / `V` / `+` / `-` / `0` from the keyboard. The existing Copy and Open buttons sit in the same toolbar, and the viewer closes from its close button or by clicking outside the picture.

### Settings

- **Unsaved-changes detection**: The Save Changes button only refreshed from DOM events on the settings panel, which fire before the wallpaper dialog and the colour sampling finish. Picking a wallpaper image therefore left the button disabled, and the light/dark match needed a second click to register. Every draft change now refreshes the button and the unsaved badge when it lands, whatever its timing.

### Release tooling

- **Frontend files not committed**: `dist/` in `.gitignore` matched `frontend/dist/` as well as the build output directory, so newly added frontend files were never committed. The rule is anchored to the repository root now, and the editor and viewer scripts ship with the source.
