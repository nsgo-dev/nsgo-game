package datatablewatch_test

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable/datatablewatch"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
)

type enemy struct {
	ID string `table:"enemy_id"`
	HP int    `table:"hp"`
}

// Watch registers a table with the development file watcher, so saving an edit reloads the rows into the running game without a restart.
func ExampleWatch() {
	dir, err := os.MkdirTemp("", "datatablewatch")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "enemies.csv")
	if err := os.WriteFile(path, []byte("enemy_id,hp\ngoblin,40\n"), 0o644); err != nil {
		fmt.Println(err)
		return
	}
	tbl, err := datatable.NewTable[enemy](path)
	if err != nil {
		fmt.Println(err)
		return
	}

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	watcher := hotreload.NewWatcher(root, dir)
	defer watcher.Stop()
	datatablewatch.Watch(tbl, watcher, func(rows []enemy) {})

	fmt.Println(len(tbl.Rows()), tbl.Version())
	// Output: 1 1
}
