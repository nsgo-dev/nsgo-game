package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
)

// updateVillager walks v one tile at a time toward where its schedule has it now, waiting while the player or another villager is in the way.
func (g *Game) updateVillager(v *villager, dt time.Duration) {
	if v.walk > 0 {
		v.walk -= dt
		if v.walk > 0 {
			return
		}
		v.walk = 0
	}
	v.from = v.at
	target := v.def.target(g.clock.Minute)
	if v.at == target {
		return
	}
	next, ok := g.c.farm.nextStep(v.at, target)
	if !ok || next == g.pos || g.villagerAt(next) != nil {
		return
	}
	v.at, v.walk = next, villagerStep
}

// nextStep returns the first step of the shortest walkable path from a to b, and false when there is none.
func (m *FarmMap) nextStep(a, b Cell) (Cell, bool) {
	// Search from b so that each cell reached knows its next step toward b.
	toward := map[Cell]Cell{b: b}
	queue := []Cell{b}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		for _, d := range []dir{dirUp, dirDown, dirLeft, dirRight} {
			n := c.step(d)
			if _, seen := toward[n]; seen {
				continue
			}
			if n == a {
				return c, true
			}
			if m.walkable(n) {
				toward[n] = c
				queue = append(queue, n)
			}
		}
	}
	return a, false
}

// meet gives the villager v the held item as a gift, or greets them.
func (g *Game) meet(v *villager) {
	held := g.held()
	gifts := v.def.Gifts
	if gifts == nil || held.Empty() || g.isTool(held.Item) {
		g.say(fmt.Sprintf("%s: %s! %s", v.def.Name, greeting(g.clock.Minute), g.friendshipLine(v)))
		return
	}
	if g.gifted[v.def.ID] {
		g.say(fmt.Sprintf("%s has had a gift today. Come back tomorrow.", v.def.Name))
		return
	}
	check(g.bag.Remove(held.Item, 1))
	name := strings.ToLower(g.c.itemName(held.Item))
	points, reaction := giftOther, fmt.Sprintf("Thanks for the %s.", name)
	switch {
	case slices.Contains(gifts.Loved, held.Item):
		points, reaction = giftLoved, fmt.Sprintf("A %s? I love it!", name)
	case slices.Contains(gifts.Liked, held.Item):
		points, reaction = giftLiked, fmt.Sprintf("Oh, a %s. I like these.", name)
	}
	g.friendship[v.def.ID] += points
	g.gifted[v.def.ID] = true
	g.say(fmt.Sprintf("%s: %s (friendship +%d)", v.def.Name, reaction, points))
	g.rev++
}

// friendshipLine describes how well the player knows v.
func (g *Game) friendshipLine(v *villager) string {
	switch f := g.friendship[v.def.ID]; {
	case f >= 250:
		return "Good to see my friend."
	case f > 0:
		return "Nice to see you again."
	}
	return "You must be the new farmer."
}

// greeting returns what people say at minute of the day.
func greeting(minute int) string {
	switch {
	case minute < 12*60:
		return "Good morning"
	case minute < 18*60:
		return "Good afternoon"
	}
	return "Good evening"
}

// isTool reports whether item is one of the tools.
func (g *Game) isTool(item string) bool {
	def, _ := g.c.items.Item(item)
	return def.HasTag(tagTool)
}

// shopkeeper returns the villager who keeps the shop, nil when nobody does.
func (g *Game) shopkeeper() *villager {
	for _, v := range g.people {
		if v.def.Shop != nil {
			return v
		}
	}
	return nil
}

// openShop opens the shop at the counter when it is open.
func (g *Game) openShop() {
	keeper := g.shopkeeper()
	if keeper == nil {
		return
	}
	shop := keeper.def.Shop
	if !shop.open(g.clock.Minute) {
		g.say(fmt.Sprintf("The shop is closed. %s keeps it open from %s to %s.", keeper.def.Name, shop.Opens, shop.Closes))
		return
	}
	g.showMenu(g.shopMenu(0))
}

// shopMenu returns the shop's menu with entry sel selected.
func (g *Game) shopMenu(sel int) *menu {
	keeper := g.shopkeeper()
	m := &menu{kind: menuShop, title: keeper.def.Name + "'s Shop", lines: []string{fmt.Sprintf("Coins: %dg", g.coins)}, sel: sel}
	for _, item := range keeper.def.Shop.Sells {
		price := g.c.stat(item, statPrice)
		m.items = append(m.items, menuItem{id: "buy-" + item, label: fmt.Sprintf("%s: %dg", g.c.itemName(item), price), disabled: g.coins < price})
	}
	m.items = append(m.items, menuItem{id: "leave", label: "Leave"})
	return m
}

// buy buys one item at its price.
func (g *Game) buy(item string) {
	price := g.c.stat(item, statPrice)
	if g.coins < price {
		return
	}
	if err := g.bag.AddAll(item, 1); err != nil {
		g.say("The bag is full.")
		return
	}
	g.coins -= price
	g.showMenu(g.shopMenu(g.menu.sel))
}

// openWorkbench opens the crafting menu.
func (g *Game) openWorkbench() { g.showMenu(g.workbenchMenu(0)) }

// workbenchMenu returns the workbench's menu with entry sel selected.
func (g *Game) workbenchMenu(sel int) *menu {
	m := &menu{kind: menuWorkbench, title: "Workbench", sel: sel}
	for _, r := range g.c.recipes {
		var needs []string
		can := true
		for _, in := range r.Inputs {
			needs = append(needs, fmt.Sprintf("%d %s", in.Count, g.c.itemName(in.Item)))
			can = can && g.bag.Count(in.Item) >= in.Count
		}
		m.items = append(m.items, menuItem{id: "craft-" + r.ID, label: fmt.Sprintf("%s: %s", g.c.itemName(r.Outputs[0].Item), strings.Join(needs, ", ")), disabled: !can})
	}
	m.items = append(m.items, menuItem{id: "leave", label: "Leave"})
	return m
}

// craft makes the recipe with id from the bag.
func (g *Game) craft(id string) {
	i := slices.IndexFunc(g.c.recipes, func(r RecipeDef) bool { return r.ID == id })
	if i < 0 {
		return
	}
	r := &g.c.recipes[i]
	if err := inventory.Craft(g.bag, r.recipe()); err != nil {
		g.say("Could not make it: " + err.Error())
		return
	}
	g.say(fmt.Sprintf("Made %s.", g.c.itemName(r.Outputs[0].Item)))
	g.showMenu(g.workbenchMenu(g.menu.sel))
}
