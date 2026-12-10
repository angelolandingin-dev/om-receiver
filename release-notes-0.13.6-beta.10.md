> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.5`.

### Messages Load Again After Image Dimension Changes

- **Message select columns (`img_width` / `img_height`)**: The 0.13.6-beta.8 change added `ImgWidth` / `ImgHeight` to the message scan but not to the `SELECT` column lists, so every `rows.Scan` in `scanMessagesRaw` failed with a column-count mismatch and no messages loaded in Outpost. Both column lists (`buildSelectMessageCols` and the `selectMessageCols` fallback) now include `img_width` / `img_height` in scan order, so messages load again. Sorry for the breakage in beta.8 and beta.9; both are superseded by this build.

**Full Changelog**: https://github.com/angelolandingin-dev/outpost/compare/v0.13.6-beta.9...v0.13.6-beta.10
