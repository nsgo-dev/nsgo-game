### Fixed

- `pkg/assets`: a sound hot reload no longer closes the replaced `*audio.Sound`, so looping music and sounds the game kept from `Group.Sound` or `Manager.Sound` (such as a `sound.Mixer` effect) keep playing after `Reload` or `ReloadGroup`; replaced sounds close when the group is released (#4475).
