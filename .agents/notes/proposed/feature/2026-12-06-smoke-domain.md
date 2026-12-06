# Deterministic smoke and fire domains

Status: proposed

Issue #3272 defines a CPU stable-fluids smoke domain for scene files. The contract keeps simulation deterministic with fixed float32 stepping, bounded grids, explicit iteration counts, and seek-from-zero/checkpoint behavior. Rendering consumes the resulting density and temperature volume through the existing fog path, while analytic fog remains unchanged.

The scene format must validate resolution and cell limits, reject unknown source references and non-finite physics, and preserve round-trip YAML. Device capability checks belong to renderer construction because scene build is device-independent. GPU compute and adaptive grids are deferred to keep portability and deterministic software rendering.
