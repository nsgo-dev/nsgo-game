### Added

- `game/template/shell2d`: Comet Catch, a template of an ordinary NSGo app with a game as one of its pages: Home, Settings, Stats and Credits on a `base.Nav` stack of NSGo's `ui` controls, and a dodge-and-collect arcade game as one route that pauses its loop and mixer while a page covers it, stops when its page leaves, keeps a run left in progress for Continue, and reads the one `save.DefaultSettingsStore` the Settings page writes through `ui.Tabs`, `ui.Slider` and `ui.Switch`, including rebinding for the keyboard and a controller; `game new -template shell2d` creates it (#3355).
