> **Pre-release build** — only offered to users who enabled **Settings → System → Include pre-release builds**. Stable remains `v0.13.5`.

### Official Output Compatibility: Zero Recents Fix
- **Empty `seen_date` / `message_read_date` breaking recents**: Outpost wrote `''` for unknown seen/read times in `OMLog.db3`. Official Output maps those columns to nullable `DateTime?` and its recents query dereferences `MessageReadDate.Value`, so a single empty string throws and empties the entire Recent tab (0 chats). Writes now use `NULL` when the time is unknown.
- **Post-backlog repair pass**: `repairOMLogCompatibility` now runs again after backlog sync lands, since sync can reinsert rows with empty dates after the initial repair.

**Full Changelog**: https://github.com/angelolandingin-dev/outpost/compare/v0.13.6-beta.4...v0.13.6-beta.5
