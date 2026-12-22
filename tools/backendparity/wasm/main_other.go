//go:build !(js && wasm)

// Command wasm is the WebAssembly 3D visual parity harness for Chromium WebGPU
// and WebGL2 testing. Build it with GOOS=js GOARCH=wasm or:
//
//	go tool nsgo build -target web -output <dir> ./backendparity/wasm
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "tools/backendparity/wasm targets WebAssembly (GOOS=js GOARCH=wasm); run via go tool nsgo build -target web")
	os.Exit(1)
}
