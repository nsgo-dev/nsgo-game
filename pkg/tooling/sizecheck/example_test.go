package sizecheck_test

import (
	"bytes"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/sizecheck"
)

// MeasureWasm reports a WebAssembly binary's raw and gzipped sizes; EvaluateBudget checks them against a budget such as benchmarks/web-budget.json.
func ExampleMeasureWasm() {
	wasm := bytes.Repeat([]byte("a"), 64)
	m, err := sizecheck.MeasureWasm(wasm)
	if err != nil {
		fmt.Println(err)
		return
	}
	report := sizecheck.EvaluateBudget(sizecheck.BudgetFile{
		Target:       "game.wasm",
		MaxRawBytes:  m.RawBytes,
		MaxGzipBytes: m.GzipBytes,
	}, m)
	fmt.Println(report.Passed(), m.RawBytes)
	// Output: true 64
}
