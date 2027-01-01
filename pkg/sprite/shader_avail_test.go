//go:build !nsgo_noshader && !nsgo_nokage

package sprite_test

const (
	// hasShaders reports whether the built-in shaders, which are precompiled, can be loaded.
	hasShaders = true
	// hasShaderCompiler reports whether Kage source can be compiled at run time.
	hasShaderCompiler = true
)
