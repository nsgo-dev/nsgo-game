### Added

- `inventory`: `Container.AddAt` places items into one specific slot without touching other slots, and `Container.AddWithOptions`, `Container.AddAllWithOptions` and `Container.RoomWithOptions` take `AddOptions{Data, CanMerge}` so callers can veto merging into chosen stacks (#3910).
