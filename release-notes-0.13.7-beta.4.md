> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.6`.

### Image editor

- **Zoom follows the cursor**: the wheel used to size the picture with one fit calculation and redraw it with another, so every tick moved the picture somewhere you were not pointing. Zoom, the redraw and the pan clamp now read the same geometry, and the point under the cursor stays under the cursor. Checked at 5×: the pixel under the pointer is identical before and after zooming in and back out.
- **Zoom buttons and keys centre the picture**: `+`, `-` and the keyboard shortcuts zoom about the middle of the stage instead of jumping, and zoom never goes below fit, so the picture cannot shrink out of reach. The percentage in the dock resets zoom and re-centres in one click.
- **Panning stops at the edge**: dragging used to push the picture entirely out of the stage with no way back. Pan is now clamped to the picture's own edges, and it resets when zoom returns to fit.
- **Undo and redo icons**: both were drawn with paths that curl into the glyph at small sizes; they are now clean mirrored arrows, and the two read as a pair with the rotate and reset buttons.
- **Broken characters in the editor chrome**: the close button, the size separators and the dimension readout were showing `âœ•`, `Â·` and `Â×` because the file had been saved with double-encoded text. The file is clean UTF-8 again, so the close button shows ✕ and the readout reads `1200 × 800 · 31 KB · 0°`.
