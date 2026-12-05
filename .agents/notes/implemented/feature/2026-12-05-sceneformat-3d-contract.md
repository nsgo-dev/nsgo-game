# Sceneformat 3D physics contract coverage

The sceneformat registry now has a regression test covering every runtime-facing body3d and collider3d field, including terrain and material references. This keeps authored scenes aligned with the physics builder while preserving strict rejection of unknown collider shapes.
