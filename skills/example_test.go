package skills_test

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/skills"
)

// The embedded skill lists SKILL.md, whose front matter names the skill an agent loads.
func Example() {
	fmt.Println(slices.Contains(skills.Files(), "SKILL.md"))
	data, err := skills.ReadFile("SKILL.md")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(bytes.Contains(data, []byte("name: nsgo-game")))

	_, err = skills.ReadFile("../go.mod")
	fmt.Println(err)
	// Output:
	// true
	// true
	// read ../go.mod: invalid argument
}
