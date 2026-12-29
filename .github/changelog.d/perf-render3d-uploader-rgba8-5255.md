### Changed

- `render3d`: accelerate `PixelBufferFromImageRGBA8`, `EncodedImage.Decode`, CPU box downscaling, and `Uploader` streaming texture decode/mip-packing with 2x2 YCbCr 4:2:0 chroma reuse, branchless clamping, zero-copy/in-place owned PNG decoding, division-free RGBA unpremultiplication, separable streaming box downscaling for non-2x2 sizes, and size-bucketed pooled staging buffers (#5255).
