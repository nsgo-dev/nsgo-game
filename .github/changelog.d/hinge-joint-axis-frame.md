### Fixed

- `physics3d`: `NewHingeJoint` converts the axis, given in body A's local space, into body B's local space, so hinges between differently oriented bodies turn around one world axis (#4031).
