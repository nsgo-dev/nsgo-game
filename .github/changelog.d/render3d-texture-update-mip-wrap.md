### Added

- `game/render3d`: dynamic texture sub-rectangle updates (`GPUTexture.UpdateRegion`, `GPUTexture.UpdateSubImage`), caller-supplied mipmap chain uploads and per-level updates (`UploadTextureMips`, `GPUTexture.UpdateMip`), GPU mipmap generation (`TextureUpload.GPUMipmaps`, `GPUTexture.GenerateMipmaps`), and non-owning external GPU texture wrappers (`WrapGPUTexture`, `GPUTexture.Owned`) (#4276).
