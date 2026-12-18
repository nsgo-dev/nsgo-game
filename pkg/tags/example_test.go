package tags_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func ExampleParse() {
	reg, err := tags.Parse([]byte(`version: 1
tags:
  - name: status.debuff.stun
  - name: ability.fire
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	// Parents of declared tags are implied; HasDeclared checks explicit entries only.
	fmt.Println(reg.Has("ability.fire"), reg.Has("ability"), reg.HasDeclared("ability"))

	// Encode writes only declared tags, sorted by name.
	out, err := tags.Encode(reg)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(string(out))
	// Output:
	// true true false
	// version: 1
	// tags:
	//   - name: ability.fire
	//   - name: status.debuff.stun
}

func ExampleContainer() {
	reg, err := tags.NewRegistry(tags.Definition{Name: "status.debuff.stun"})
	if err != nil {
		fmt.Println(err)
		return
	}
	stun := reg.MustLookup("status.debuff.stun")
	debuff := reg.MustLookup("status.debuff")

	c := tags.NewContainer(reg)
	// Two effects stun the entity, so the tag holds two references.
	c.Add(stun)
	c.Add(stun)

	// Has matches parents; HasExact matches only the tag itself.
	fmt.Println(c.Has(debuff), c.HasExact(debuff))

	c.Remove(stun)
	fmt.Println("after one removal:", c.HasExact(stun))
	c.Remove(stun)
	fmt.Println("after two removals:", c.HasExact(stun), c.Len())
	// Output:
	// true false
	// after one removal: true
	// after two removals: false 0
}

func ExampleQuery_Match() {
	reg, err := tags.NewRegistry(
		tags.Definition{Name: "ability.fire"},
		tags.Definition{Name: "ability.ice"},
		tags.Definition{Name: "status.debuff.stun"},
		tags.Definition{Name: "status.immune.stun"},
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	q, err := reg.ParseQuery([]byte(`all:
  - ability
  - any: [ability.ice, status.debuff]
none:
  - status.immune
`))
	if err != nil {
		fmt.Println(err)
		return
	}

	c := tags.NewContainer(reg)
	c.Add(reg.MustLookup("ability.fire"))
	c.Add(reg.MustLookup("status.debuff.stun"))
	fmt.Println(q.Match(c))

	// Gaining an immunity rules the entity out.
	c.Add(reg.MustLookup("status.immune.stun"))
	fmt.Println(q.Match(c))
	// Output:
	// true
	// false
}
