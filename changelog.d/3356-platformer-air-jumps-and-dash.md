### Added

- `pkg/platformer`: optional air jumps (`air_jumps`, `air_jump_speed`, `JumpAir`) and horizontal dash (`dash_speed`, `dash_time`, `dash_cooldown`, `Input.DashPressed`, `StepResult.DashStarted`, `StepResult.Dashing`, `StepResult.DashDir`) that default to off for existing configs, reset air moves on landing and wall contact, and round-trip through `ControllerSnapshot` (#3356).
