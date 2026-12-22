//go:build js && wasm

// Command wasm renders every scene in the 7-category 3D backend visual parity
// corpus on the browser's active NSGo GPU backend (WebGPU or WebGL2 fallback)
// and publishes base64-encoded PNG readbacks on window.__nsgoBackendParityResult
// for tools/backendparity/run-web.mjs to compare against software references.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"syscall/js"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	parityW = scenemodel.BackendParityWidth
	parityH = scenemodel.BackendParityHeight
)

type wasmSceneResult struct {
	Name      string `json:"name"`
	Category  string `json:"category"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	PNGBase64 string `json:"pngBase64,omitempty"`
	Error     string `json:"error,omitempty"`
}

type wasmParityResult struct {
	API     string            `json:"api"`
	Adapter string            `json:"adapter"`
	Width   int               `json:"width"`
	Height  int               `json:"height"`
	Error   string            `json:"error,omitempty"`
	Scenes  []wasmSceneResult `json:"scenes"`
}

func publishResult(res wasmParityResult) {
	data, err := json.Marshal(res)
	if err != nil {
		js.Global().Set("__nsgoBackendParityResult", fmt.Sprintf(`{"error":%q}`, err.Error()))
		return
	}
	js.Global().Set("__nsgoBackendParityResult", string(data))
}

func Root(cx *core.Scope) core.Node {
	var (
		dev       *gpu.Device
		corpus    []scenemodel.BackendParityScene
		results   []wasmSceneResult
		sceneIdx  int
		waiting   bool
		done      bool
		activeErr string
		cleanupFn func() error
	)

	finish := func(topErr string) {
		if done {
			return
		}
		done = true
		if cleanupFn != nil {
			_ = cleanupFn()
			cleanupFn = nil
		}
		res := wasmParityResult{
			Width:  parityW,
			Height: parityH,
			Error:  topErr,
			Scenes: results,
		}
		if dev != nil {
			ad := dev.Adapter()
			res.API = string(ad.API)
			res.Adapter = ad.Description
		}
		publishResult(res)
	}

	return core.View{
		Style: core.Style{
			Width:  core.Pt(parityW),
			Height: core.Pt(parityH),
		},
		Children: []core.Node{
			gpu.View(cx, gpu.ViewProps{
				TestID:      "parity-gpu-view",
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
				Style: core.Style{
					Width:  core.Pt(parityW),
					Height: core.Pt(parityH),
				},
				OnError: func(err gpu.Error) {
					fmt.Printf("backendparity-wasm: OnError scene=%d: %v\n", sceneIdx, err)
					if activeErr == "" {
						activeErr = err.Error()
					}
					if dev == nil && !done {
						finish("gpu init error: " + err.Error())
					}
				},
				OnDeviceLost: func(ev gpu.DeviceLostEvent) {
					fmt.Printf("backendparity-wasm: OnDeviceLost scene=%d: %s\n", sceneIdx, ev.Message)
					finish("gpu device lost: " + ev.Message)
				},
				OnReady: func(d *gpu.Device) {
					if done {
						return
					}
					dev = d
					ad := d.Adapter()
					fmt.Printf("backendparity-wasm: OnReady api=%s adapter=%q\n", ad.API, ad.Description)
					js.Global().Set("__nsgoBackendParityProgress", fmt.Sprintf("ready api=%s", ad.API))
					scenes, err := scenemodel.BackendParityCorpus(parityW, parityH)
					if err != nil {
						finish("BackendParityCorpus: " + err.Error())
						return
					}
					corpus = scenes
					results = make([]wasmSceneResult, 0, len(scenes))
					sceneIdx = 0
					waiting = false
					activeErr = ""
				},
				OnFrame: func(frame *gpu.Frame) {
					if done || waiting || dev == nil || len(corpus) == 0 {
						return
					}
					if sceneIdx >= len(corpus) {
						finish("")
						return
					}
					scene := corpus[sceneIdx]
					sw, sh := dev.SurfaceSize()
					if sw <= 0 || sh <= 0 {
						sw, sh = parityW, parityH
					}
					activeErr = ""
					js.Global().Set("__nsgoBackendParityProgress", fmt.Sprintf("render %d/%d %s", sceneIdx+1, len(corpus), scene.Name))
					cleanup, err := scenemodel.RecordBackendParityScene(dev, frame, scene, sw, sh)
					if err != nil {
						fmt.Printf("backendparity-wasm: record error %s: %v\n", scene.Name, err)
						results = append(results, wasmSceneResult{
							Name:     scene.Name,
							Category: scene.Category,
							Width:    sw,
							Height:   sh,
							Error:    err.Error(),
						})
						sceneIdx++
						if sceneIdx >= len(corpus) {
							finish("")
						}
						return
					}
					// Submit the recorded passes before ReadSurface, because Device.ReadSurface
					// flushes pending ops immediately and would otherwise read the previous frame.
					frame.Submit()
					cleanupFn = cleanup
					waiting = true
					curScene := scene
					w, h := sw, sh
					dev.ReadSurface(func(rgba []byte, readErr error) {
						if done {
							return
						}
						if cleanupFn != nil {
							_ = cleanupFn()
							cleanupFn = nil
						}
						entry := wasmSceneResult{
							Name:     curScene.Name,
							Category: curScene.Category,
							Width:    w,
							Height:   h,
						}
						switch {
						case readErr != nil:
							entry.Error = "ReadSurface: " + readErr.Error()
						case activeErr != "":
							entry.Error = "gpu error: " + activeErr
						case len(rgba) < w*h*4:
							entry.Error = fmt.Sprintf("ReadSurface returned %d bytes, want %d", len(rgba), w*h*4)
						default:
							// Wrap raw 8-bit GPU readback bytes in image.NRGBA so png.Encode writes
							// them losslessly without un-premultiplying partial-alpha pixels.
							img := &image.NRGBA{
								Pix:    rgba[:w*h*4],
								Stride: w * 4,
								Rect:   image.Rect(0, 0, w, h),
							}
							var buf bytes.Buffer
							if err := png.Encode(&buf, img); err != nil {
								entry.Error = "png.Encode: " + err.Error()
							} else {
								entry.PNGBase64 = base64.StdEncoding.EncodeToString(buf.Bytes())
							}
						}
						fmt.Printf("backendparity-wasm: done %d/%d %s err=%q bytes=%d\n", sceneIdx+1, len(corpus), curScene.Name, entry.Error, len(rgba))
						js.Global().Set("__nsgoBackendParityProgress", fmt.Sprintf("done %d/%d %s", sceneIdx+1, len(corpus), curScene.Name))
						results = append(results, entry)
						sceneIdx++
						waiting = false
						if sceneIdx >= len(corpus) {
							finish("")
						}
					})
				},
			}),
		},
	}
}

func main() {
	nsgo.Run(Root, nsgo.WindowSize(core.Points(parityW), core.Points(parityH)))
}
