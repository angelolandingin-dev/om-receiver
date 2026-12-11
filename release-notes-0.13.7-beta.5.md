> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.6`.

### Image viewer

- **Rotation keeps its direction**: the fourth quarter turn now animates 270° → 360° instead of snapping back through zero, so it always spins the way you clicked.
- **Long file names wrap**: the title ellipsises and the toolbar moves to a second row instead of being pushed off the card edge.
- **Reset is a labelled button**: the reset action was a 17px circular arrow that read as a blob; it is now a plain `Reset` chip in the toolbar.

### Image editor

- **Attach is fast**: the preview encode is cached and reused on untimed saves, so attaching a 12 MP photo drops from about 1.3 s to about 25 ms; an edit followed immediately by attach encodes once in roughly half a second.
- **Discard uses the app's dialog**: closing the editor asks "Discard edits?" in Outpost's own modal with a preview of the image, not the browser's native confirm.
- **Attach stops sticking**: after a save the button no longer stays on `Encoding…` the next time the editor opens.
- **Toolbar fits narrow windows**: the dock wraps onto a second row below roughly 900 px instead of running past the modal edge, and it is centred against the full modal width again.

**Full Changelog**: https://github.com/angelolandingin-dev/outpost/compare/v0.13.7-beta.4...v0.13.7-beta.5
