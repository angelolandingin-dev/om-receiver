> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.8`.

### Full audit fixes (batches 1-8)

A line-by-line diff of official's command dispatch, outbound stanzas, IQ/presence handling, and DB persistence against Outpost. Highlights:

- **Stanza shapes**: outgoing chat no longer carries `from`/`dt`/`messageid`/x-event extras; room messages go to `room/Displayname`; typing and buzz match official (buzz works in rooms too); dropped stanzas official never sends (photo-key presence broadcast, room destroy IQ, pre-submit roomconfig GET, cmd 80 on group creation).
- **IQ replies**: disco#info, version, and vCard gets now answer like official; other gets stay silent; error IQs are no longer applied as roomconfig/roster.
- **Presence/roster**: roster `pinmsg`/`hd`/`rank`/`subscription`/`title` parsed, first group only; presence attributes captured, personal-message text unescaped (`>K>`/`>P>`), mobile-offline distinguished; roster and presence changes now persist to `om_user_master`, and `UserTitle`/`PinMessageSyncDate` to `om_settings`.
- **Roomconfig**: `dt`, `notify`, and remote-server fields parsed and persisted; roomconfig pins persist; member values with `||` remote suffixes parsed.
- **Read-state sync**: cmd 74 requests sent at login (S/R/A/GA) and replies applied; cmd 89 activity log parsed (delivered, star deletions, acks, read ids, sync cursor).
- **Room list sync**: rooms the server no longer lists are deleted locally (row and photo files); stale rooms fetch fresh roomconfig by muc#owner GET.
- **Room removal**: kick/leave/delete now remove the shared `om_chatroom` row (and member rows on kick), matching official; renames overwrite stored names; removing your photo keeps the `om_user_photo` row like official.

### Same-device live refresh

- **Own messages appear live in official**: when Outpost and official run on the same device, messages sent from Outpost now show up in official immediately, and vice versa. Outpost defers its own database insert by a few seconds and skips it if official already wrote the row from the relayed copy.
- **Reactions toggle live**: the same deferral applies to reaction database writes, so a reaction made in Outpost is not toggled back off by official's relay processing on the same device. Pins needed no change: official displays them unconditionally on relay.

### Known limits

- Group "Seen by" lists remain parked (server does not relay displayed receipts for room messages).
- Not yet implemented: voice/video calls and remote desktop, drive files, plugins, client-settings sync, custom groups sync, file re-requests (cmd 66/67), casting votes from the UI (votes display), and the custom reaction emoji list setting.
