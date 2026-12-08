package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("startupcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)

	serveDir := fs.String("serve", "", "serve a built web bundle directory over HTTP with .br/.gz negotiation and print its URL as JSON")
	budgetPath := fs.String("budget", "tools/benchmarks/startup-budget.json", "path to the startup budget JSON file")
	measuredPath := fs.String("measured", "-", "path to the measurement JSON file, or - to read from stdin")
	asJSON := fs.Bool("json", false, "output the report as JSON")
	asMarkdown := fs.Bool("markdown", false, "output the report as GitHub-flavored Markdown")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "startupcheck: unexpected positional arguments")
		return 2
	}
	if *serveDir != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := serveBundle(ctx, *serveDir); err != nil {
			fmt.Fprintf(stderr, "startupcheck: %v\n", err)
			return 1
		}
		return 0
	}
	if *asJSON && *asMarkdown {
		fmt.Fprintln(stderr, "startupcheck: -json and -markdown are mutually exclusive")
		return 2
	}

	budget, err := LoadBudget(*budgetPath)
	if err != nil {
		fmt.Fprintf(stderr, "startupcheck: %v\n", err)
		return 1
	}

	var raw []byte
	if *measuredPath == "" || *measuredPath == "-" {
		raw, err = io.ReadAll(stdin)
	} else {
		raw, err = os.ReadFile(*measuredPath)
	}
	if err != nil {
		fmt.Fprintf(stderr, "startupcheck: read measurement: %v\n", err)
		return 1
	}

	measured, err := DecodeMeasurement(raw)
	if err != nil {
		fmt.Fprintf(stderr, "startupcheck: parse measurement: %v\n", err)
		return 1
	}

	rep := Evaluate(budget, measured)
	switch {
	case *asJSON:
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(stderr, "startupcheck: encode json: %v\n", err)
			return 1
		}
	case *asMarkdown:
		_, _ = io.WriteString(stdout, FormatMarkdown(rep))
	default:
		_, _ = io.WriteString(stdout, FormatText(rep))
	}

	if !rep.Passed {
		fmt.Fprintf(stderr, "startupcheck: startup budget exceeded (%d violation(s))\n", len(rep.Violations))
		return 1
	}
	return 0
}
