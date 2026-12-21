package sizecheck_test

import (
	"bytes"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/sizecheck"
)

// MeasureWasm reports a WebAssembly binary's raw, gzipped, and Brotli sizes; EvaluateBudget checks them against a budget such as tools/benchmarks/web-budget.json.
func ExampleMeasureWasm() {
	wasm := bytes.Repeat([]byte("a"), 64)
	m, err := sizecheck.MeasureWasm(wasm)
	if err != nil {
		fmt.Println(err)
		return
	}
	report := sizecheck.EvaluateBudget(sizecheck.BudgetFile{
		Target:         "game.wasm",
		MaxRawBytes:    m.RawBytes,
		MaxGzipBytes:   m.GzipBytes,
		MaxBrotliBytes: m.BrotliBytes,
	}, m)
	fmt.Println(report.Passed(), m.RawBytes, m.BrotliBytes > 0)
	// Output: true 64 true
}

func ExamplePackageFromSymbol() {
	fmt.Println(sizecheck.PackageFromSymbol("github.com/nsgo-dev/nsgo-game/pkg/render3d.(*ClusterGrid).AssignLights"))
	// Output: github.com/nsgo-dev/nsgo-game/pkg/render3d
}

func ExampleDefaultWeChatMiniGameBudget() {
	b := sizecheck.DefaultWeChatMiniGameBudget()
	fmt.Println(b.Platform, b.MaxMainBytes)
	// Output: wechat 4194304
}
