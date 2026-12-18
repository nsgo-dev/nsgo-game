package mergegame

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// OrdersVersion is the current orders YAML schema version.
const OrdersVersion = 1

// OrdersSchemaURL is where the JSON Schema of version 1 orders files is published.
const OrdersSchemaURL = "https://nsgo.games/schemas/mergeorders.v1.json"

// OrdersSchemaComment is the first line EncodeOrders writes, which points YAML editors at OrdersSchemaURL.
const OrdersSchemaComment = "# yaml-language-server: $schema=" + OrdersSchemaURL

// fixOrders is the fix of an orders error that names none of its own.
const fixOrders = "fix the orders YAML"

// Orders is a versioned list of the requests a player fills with board items, as a game's data/orders.yaml holds it.
type Orders struct {
	// Version is the format version and must be OrdersVersion.
	Version int `yaml:"version" schema:"required,const=1"`
	// Orders lists at least one order, each with a unique ID.
	Orders []Order `yaml:"orders" schema:"required,minItems=1"`
}

// Order asks for items and pays coins and XP once the board holds them all.
type Order struct {
	// ID is the order's non-empty identifier without surrounding spaces, unique within the document.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Level is the player level from which the order is offered, at least 1.
	Level int `yaml:"level" schema:"required,minimum=1"`
	// Items lists at least one request, each for a different item.
	Items []Request `yaml:"items" schema:"required,minItems=1"`
	// Coins is what filling the order pays, 0 or more.
	Coins int `yaml:"coins" schema:"required,minimum=0"`
	// XP is the experience filling the order grants, 0 or more.
	XP int `yaml:"xp" schema:"required,minimum=0"`
}

// Request is one item an order asks for and how many of it.
type Request struct {
	// Item is the requested item.
	Item Item `yaml:",inline"`
	// Count is how many of the item the order takes, at least 1.
	Count int `yaml:"count" schema:"required,minimum=1"`
}

// ParseOrders decodes and validates one canonical orders YAML document. Its errors are *loaderr.Error values naming the field at fault. It does not check that the items exist; see [Orders.Check].
func ParseOrders(data []byte) (Orders, error) {
	var o Orders
	if err := decodeYAML(data, &o, "orders", fixOrders); err != nil {
		return Orders{}, err
	}
	if err := o.Validate(); err != nil {
		return Orders{}, loaderr.Locate(err, "", data, fixOrders)
	}
	return o, nil
}

// EncodeOrders validates o and writes its deterministic YAML representation after OrdersSchemaComment.
func EncodeOrders(o Orders) ([]byte, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(OrdersSchemaComment, o)
}

// Validate reports whether o has a supported version and well-formed orders with unique IDs.
func (o Orders) Validate() error {
	if o.Version != OrdersVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", OrdersVersion), "mergegame: unsupported orders version %d, want %d", o.Version, OrdersVersion)
	}
	if len(o.Orders) == 0 {
		return loaderr.Errorf("orders", "list at least one order", "mergegame: at least one order is required")
	}
	seen := map[string]bool{}
	for i, ord := range o.Orders {
		field := loaderr.Path("orders", i)
		if !validID(ord.ID) {
			return loaderr.Errorf(loaderr.Join(field, "id"), "write a non-empty id without surrounding spaces", "mergegame: orders[%d].id must be non-empty and trimmed", i)
		}
		if seen[ord.ID] {
			return loaderr.Errorf(loaderr.Join(field, "id"), "give each order its own id", "mergegame: duplicate order %q", ord.ID)
		}
		seen[ord.ID] = true
		if ord.Level < 1 {
			return loaderr.Errorf(loaderr.Join(field, "level"), "set level to 1 or more", "mergegame: order %q has level %d", ord.ID, ord.Level)
		}
		if len(ord.Items) == 0 {
			return loaderr.Errorf(loaderr.Join(field, "items"), "list at least one item", "mergegame: order %q requests no items", ord.ID)
		}
		itemSeen := map[Item]bool{}
		for ri, req := range ord.Items {
			rf := loaderr.Join(field, "items", ri)
			if err := req.Item.validate(rf); err != nil {
				return err
			}
			if itemSeen[req.Item] {
				return loaderr.Errorf(loaderr.Join(rf, "tier"), "list each item once and raise its count instead", "mergegame: order %q requests %s twice", ord.ID, req.Item)
			}
			itemSeen[req.Item] = true
			if req.Count < 1 {
				return loaderr.Errorf(loaderr.Join(rf, "count"), "set count to 1 or more", "mergegame: order %q requests %d of %s", ord.ID, req.Count, req.Item)
			}
		}
		if ord.Coins < 0 {
			return loaderr.Errorf(loaderr.Join(field, "coins"), "set coins to 0 or more", "mergegame: order %q pays negative coins", ord.ID)
		}
		if ord.XP < 0 {
			return loaderr.Errorf(loaderr.Join(field, "xp"), "set xp to 0 or more", "mergegame: order %q grants negative xp", ord.ID)
		}
	}
	return nil
}

// Check reports the first request of o whose item is not a tier of chains, as a *loaderr.Error naming its field.
func (o Orders) Check(chains Document) error {
	for i, ord := range o.Orders {
		for ri, req := range ord.Items {
			if err := req.Item.check(chains, loaderr.Path("orders", i, "items", ri)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Offered returns, in document order, the orders offered at player level, those whose Level is at most level.
func (o Orders) Offered(level int) []Order {
	var out []Order
	for _, ord := range o.Orders {
		if ord.Level <= level {
			out = append(out, ord)
		}
	}
	return out
}
