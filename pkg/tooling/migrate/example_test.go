package migrate_test

import (
	"fmt"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/migrate"
)

// Upgrade every scene and cutscene of a project to the versions the engine writes, as `game migrate` does, and print what changed.
func ExampleRegistry_Plan() {
	project := fstest.MapFS{
		"scenes/title.scene.yaml":       {Data: []byte("version: 2\nname: Title\n")},
		"cutscenes/intro.cutscene.yaml": {Data: []byte("version: 1\nsource: asset:cutscenes/intro.mp4\n")},
	}
	// The resolver is only called for a version 1 game.yaml that lists editor plugins.
	reg, err := migrate.Builtin(nil)
	if err != nil {
		panic(err)
	}
	results, err := reg.Plan(project, nil)
	if err != nil {
		panic(err)
	}
	for _, r := range results {
		fmt.Printf("%s: %s version %d to %d\n", r.Name, r.Format, r.From, r.To)
	}
	// Output:
	// cutscenes/intro.cutscene.yaml: cutscene version 1 to 2
	// scenes/title.scene.yaml: scene version 2 to 4
}

// Register a format of a game's own with a step that renames a field.
func ExampleRegistry_Migrate() {
	reg, err := migrate.NewRegistry(migrate.Format{
		Name:    "waves",
		Match:   func(name string) bool { return name == "waves.yaml" },
		Current: 2,
		Steps: []migrate.Step{{From: 1, To: 2, Apply: func(f *migrate.File) error {
			f.Set("spawns", f.Get("enemies"))
			f.Delete("enemies")
			return nil
		}}},
		Canonical: func(data []byte) ([]byte, error) { return data, nil },
	})
	if err != nil {
		panic(err)
	}
	res, err := reg.Migrate("waves.yaml", []byte("version: 1\nenemies: [slime, bat]\n"), nil)
	if err != nil {
		panic(err)
	}
	fmt.Print(string(res.Data))
	// Output:
	// version: 2
	// spawns: [slime, bat]
}
