> **Pre-release build** - only offered to users who enabled **Settings -> System -> Include pre-release builds**. Stable remains `v0.13.6`.

### Group file receive from the official client fixed

- **Zero-host routing**: bytestream offers with no streamhost children now reach the receiver. Group fanout carries none, and the discovered relay candidate supplies the route. DM receive already worked in beta.8.
