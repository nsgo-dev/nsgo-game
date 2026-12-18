package godebug_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/godebug"
)

// ExampleParseListenAddress turns Delve's announcement into an IDE attach configuration.
func ExampleParseListenAddress() {
	host, port, ok := godebug.ParseListenAddress("API server listening at: 127.0.0.1:40000")
	fmt.Println(host, port, ok)
	_, _, ok = godebug.ParseListenAddress("building game...")
	fmt.Println(ok)
	fmt.Println(godebug.AttachConfigJSON(host, port))
	// Output:
	// 127.0.0.1 40000 true
	// false
	// {
	//   "name": "Attach to game",
	//   "type": "go",
	//   "request": "attach",
	//   "mode": "remote",
	//   "debugAdapter": "dlv-dap",
	//   "host": "127.0.0.1",
	//   "port": 40000
	// }
}

// ExampleUpsertVSCodeLaunchConfig adds the attach configuration to an existing launch.json and later updates its port in place.
func ExampleUpsertVSCodeLaunchConfig() {
	dir, err := os.MkdirTemp("", "godebug-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	_ = os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755)
	existing := `{"version": "0.2.0", "configurations": [{"name": "Run tests", "type": "go"}]}`
	_ = os.WriteFile(filepath.Join(dir, ".vscode", "launch.json"), []byte(existing), 0o644)

	fmt.Println(godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 40000))
	fmt.Println(godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 40001))

	data, _ := os.ReadFile(filepath.Join(dir, ".vscode", "launch.json"))
	var file struct {
		Configurations []struct {
			Name string `json:"name"`
			Port int    `json:"port"`
		} `json:"configurations"`
	}
	_ = json.Unmarshal(data, &file)
	for _, c := range file.Configurations {
		fmt.Printf("%s port=%d\n", c.Name, c.Port)
	}
	// Output:
	// <nil>
	// <nil>
	// Run tests port=0
	// Attach to game port=40001
}
