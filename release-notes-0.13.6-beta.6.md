## What's fixed

- Fixes official Output showing no recent chats after Outpost writes message history. Outpost wrote messages with empty dates, which broke the official app's recent chats list.
- Messages whose read or seen time is unknown now use a fixed placeholder date instead of an empty value, so official Output keeps working.

**Full Changelog**: https://github.com/angelolandingin-dev/outpost/compare/v0.13.6-beta.5...v0.13.6-beta.6

> Note: if official Output already shows no recents, update Outpost first, then restart official Output once. A one-time repair of existing message history is also included in this update.
