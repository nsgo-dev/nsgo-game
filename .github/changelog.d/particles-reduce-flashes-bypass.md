### Fixed

- `particles`: `ReduceFlashes` now reaches 3D sub-emitter children, nested ones and `SimulatedEmitter3D.SetReduceFlashes` included, capping their opacity, desaturating red and rate-limiting their scheduled bursts, and caps and desaturates 2D and 3D particle trails, live and fading (#4560).
