# Material alpha modes in scenemodel

Material files now map explicit alpha modes to render3d pipelines. Omitted mode preserves legacy opacity-based blending; cutout uses the configured cutoff, blend always uses alpha blending, and opaque forces depth-writing opaque rendering.
