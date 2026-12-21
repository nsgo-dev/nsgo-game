### Added

- `pkg/sound`, `pkg/resource`: interactive music transitions can enter the destination at the outgoing clip's position (`MusicTransition.Enter`, `enter: start | sameTime | sameBar`), and `InteractiveMusic.Stinger` plays a non-looping clip over the music on the next beat or bar, with an optional `stingers:` list in `*.music.yaml` (#4168).
