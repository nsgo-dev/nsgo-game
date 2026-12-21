### Fixed

- `pkg/particles`: a particle resting on a collider no longer reports a collision event and fires `TriggerOnCollision` / `atCollision` sub-emitters on every step; 2D and 3D emitters report a collision only when contact begins (#4559).
