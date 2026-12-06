// Command caverunperf validates and renders the reproducible Cave Run 1000-sprite performance report.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	input := flag.String("in", "benchmarks/caverun-sprites.yaml", "performance report to validate")
	markdown := flag.Bool("markdown", false, "print the report as a Markdown table")
	flag.Parse()
	report, err := LoadReportFile(*input)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *markdown {
		if err := report.Markdown(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	fmt.Printf("%s: %d targets validated (%d measured, %d pending)\n", *input, len(report.Targets), measuredCount(report), len(report.Targets)-measuredCount(report))
}

func measuredCount(report Report) int {
	n := 0
	for _, target := range report.Targets {
		if target.Status == "measured" {
			n++
		}
	}
	return n
}
