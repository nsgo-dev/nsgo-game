// Command cyclesimport converts an nsgo-cycles scene into NSGo Game files: a GLB model, a version 4 scene file and, with -bake, path-traced lightmaps and their *.lightmaps.yaml sidecar.
//
// Usage:
//
//	go run github.com/nsgo-dev/game/pkg/tooling/cycles3d/cmd/cyclesimport [flags] scene.yaml
//
// It writes <dir>/<name>.glb, <dir>/<name>.scene.yaml and, when baking, <dir>/<name>.lightmaps.yaml with one lightmap per mesh object, under the project root, and prints what the conversion could not carry over.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/game/pkg/tooling/cycles3d"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "cyclesimport:", err)
		}
		os.Exit(2)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("cyclesimport", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: cyclesimport [flags] scene.yaml")
		fs.PrintDefaults()
	}
	root := fs.String("root", ".", "project root the files go under")
	dir := fs.String("dir", "", "directory of the files, as a slash-separated path from the project root")
	name := fs.String("name", "", "base name of the files (default: the scene file's name without its extension)")
	frame := fs.Float64("frame", 0, "frame of the animation to convert")
	doBake := fs.Bool("bake", false, "bake a lightmap for every mesh object with a UV map")
	size := fs.Int("size", cycles3d.DefaultLightmapSize, "lightmap width and height in texels")
	samples := fs.Int("samples", 0, "paths per texel (default: the scene's render samples)")
	threads := fs.Int("threads", 0, "goroutines that trace (default: every core)")
	denoise := fs.Bool("denoise", false, "denoise lightmaps")
	uv := fs.String("uv", "", "UV map lightmaps follow (default: each object's second map, or its only one)")
	margin := fs.Int("margin", cycles3d.DefaultMargin, "texels lightmaps spread past UV islands")
	format := fs.String("format", cycles3d.FormatRGBM, "lightmap format: rgbm (PNG) or hdr (Radiance)")
	rgbmRange := fs.Float64("rgbm-range", 0, "largest value an RGBM lightmap holds (default 8)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("give one scene file")
	}
	src := fs.Arg(0)
	s, err := cycles3d.ReadFile(src)
	if err != nil {
		return err
	}
	opts := cycles3d.Options{Name: *name, Dir: *dir, Frame: *frame}
	if opts.Name == "" {
		opts.Name = strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	}
	if *doBake {
		opts.Bake = &cycles3d.BakeOptions{Size: *size, Samples: *samples, Threads: *threads, Denoise: *denoise,
			UVMap: *uv, Margin: *margin, Format: *format, RGBMMaxRange: float32(*rgbmRange)}
	}
	res, err := cycles3d.Convert(ctx, s, opts)
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	for _, r := range res.Bakes {
		fmt.Fprint(stdout, r.String())
	}
	if err := res.WriteDir(*root); err != nil {
		return err
	}
	for _, f := range slices.Sorted(func(yield func(string) bool) {
		for f := range res.Files {
			if !yield(f) {
				return
			}
		}
	}) {
		fmt.Fprintln(stdout, "wrote", f)
	}
	return nil
}
