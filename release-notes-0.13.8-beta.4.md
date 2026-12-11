> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.7`.

### Room photo fetch fixed

- **Server keys at login**: Outpost now sends the cmd 44 room list sync at login, as official does. The reply carries each room's current photo key, so photos set on other clients download even when the local database never learned the key. Photos removed on the server are cleared locally too.

### Edit Chat Room dialog

- **One dialog for room settings**: the inspector's Rename and Change photo buttons are replaced by "Edit group", opening an Edit Chat Room dialog mirroring official: group photo with change and remove, name, searchable available/selected user lists, "Only Admin can send messages" and "Allow users to leave room" toggles.
- **Official save shape**: Save submits the same muc#owner form official sends, preserving member roles and keeping the owner. A new photo uploads through the room profile transfer; removing a photo sends `pkey=''` so the server clears it for everyone.

### Known limit

- "Allow users to leave room" is not stored locally yet, so the dialog always opens with it on. Group seen remains parked: no displayed receipts arrive for room messages.
