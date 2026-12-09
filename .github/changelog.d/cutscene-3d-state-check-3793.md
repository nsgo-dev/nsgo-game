### Added

- `anim3d`: `StateMachine.HasState` and `Graph.HasState` report whether a state can be switched to (#3793).

### Changed

- `cutscene`: `NewTimelinePlayer` refuses a 3D actor `state` clip, or a `move3d` clip's `state`, that would silently do nothing: its actor's `StateMachine` or `Graph` has no such state, or neither resolves the actor and `OnActorState` is nil. The error is at `tracks[i].clips[c].state`, names the actor, and says to pass a resolver, handle the state in `OnActorState`, or use an `animation` track (#3793).
