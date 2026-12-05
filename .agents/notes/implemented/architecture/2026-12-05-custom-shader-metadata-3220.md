# Preserve custom shader material metadata

`resource.Material` already accepts custom shader paths and typed parameters, but `scenemodel.MaterialFromFile` discarded them. This change carries the metadata into the built material while keeping renderer binding separate so existing rendering remains unchanged. A pointer is used for parameter maps to preserve value comparability of `scenemodel.Material`.
