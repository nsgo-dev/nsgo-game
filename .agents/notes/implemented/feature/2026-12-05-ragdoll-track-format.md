# Ragdoll timeline format contract

The cutscene format now reserves the built-in `ragdoll` track kind and validates its target and clip fields. A clip accepts deterministic timing/blending fields and an optional initial `velocity`; simulation and scene component wiring remain follow-up work. Reserving the kind in the core parser prevents custom registrations from diverging from the eventual runtime API.
