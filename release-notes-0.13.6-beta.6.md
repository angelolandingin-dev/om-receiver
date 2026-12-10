> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.5`.

### Official Output Compatibility: Zero Recents Fix (Sentinel Dates)
- **Sentinel `1900-01-01 00:00:00` for unknown seen/read times**: Beta.5 wrote `NULL` for unknown `seen_date` / `message_read_date`, but official Output's recents query still dereferences `MessageReadDate.Value` on `NULL` and empties the whole Recent tab. Unknown values now write Output Messenger's own sentinel `1900-01-01 00:00:00` (its `UserLog` default), matching what the official client writes, so the Recent tab loads again.
- **Automatic repair of existing rows**: Rows written by older Outpost versions with `''` or `NULL` in `seen_date` / `message_read_date` are repaired to the sentinel on login via `repairOMLogCompatibility`, including a second pass after backlog sync re-inserts rows. No manual database edits needed; updating Outpost and restarting official Output once is enough.

**Full Changelog**: https://github.com/angelolandingin-dev/outpost/compare/v0.13.6-beta.5...v0.13.6-beta.6
