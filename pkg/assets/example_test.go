package assets_test

import (
	"fmt"
	"strings"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo/core"
)

// A Group loads a scene's assets together off the engine goroutine and reports progress as they arrive. Here a channel stands in for the host's Post, so the example runs each posted callback itself.
func ExampleGroup() {
	posted := make(chan func(), 16)
	root := core.NewRoot(core.RootOptions{Post: func(fn func()) { posted <- fn }})
	defer root.Dispose()

	files := fstest.MapFS{
		"levels/1.txt": {Data: []byte("wall wall door")},
		"credits.txt":  {Data: []byte("Made with NSGo")},
	}
	m := assets.NewManager(root, assets.WithFS(files))
	g := m.Group("level-1").
		AddBytes("credits", "asset:credits.txt").
		AddCustom("layout", "asset:levels/1.txt", func(b []byte) (any, error) { return strings.Fields(string(b)), nil }, nil)

	done := false
	g.Load(func(err error) {
		done = true
		fmt.Println("loaded:", err)
	})
	for !done {
		(<-posted)()
	}
	credits, _ := g.Bytes("credits")
	layout, _ := g.Get("layout")
	fmt.Printf("%d/%d %.0f%%\n", g.Loaded(), g.Total(), g.Progress()*100)
	fmt.Println(string(credits), layout)

	m.ReleaseGroup("level-1")
	_, ok := g.Get("layout")
	fmt.Println("after release:", ok)
	// Output:
	// loaded: <nil>
	// 2/2 100%
	// Made with NSGo [wall wall door]
	// after release: false
}
