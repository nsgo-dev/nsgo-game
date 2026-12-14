// Package inventory is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package inventory holds gameplay items: item definitions with optional per-stack data fields read from versioned YAML, slot-based containers of item stacks, typed equipment slots, atomic multi-container exchanges, versioned crafting recipe books, timed crafting queues (fixed-loop or real-time offline via pkg/idle), and snapshots that round-trip through a game/save Store.
//
// # Item definitions
//
// A Catalog is the set of ItemDef values a game knows, parsed from a version 1 or version 2 YAML document with Parse (unknown fields, duplicate IDs and trailing documents are refused) or built in code with NewCatalog. Catalog.Encode writes deterministic 2-space YAML that Parse reads back unchanged. Each definition names its maximum stack size (1 when omitted), the equipment kind it fits, free-form tags, numeric stats, and optional per-stack Data fields (such as durability, quality or custom names) with optional type, bounds and default values. A version 2 catalog also declares the items a release renamed or retired in its renamed and retired sections; RestoreContent applies them so an older save holding a removed ID still loads.
//
// # Containers and per-stack data
//
// A Container is a fixed number of slots, each empty or holding one Stack{Item, Count, Data} no larger than that item's maximum stack. Add and AddWithData top up existing stacks of the item with equal Data in slot order before filling empty slots in slot order, and return what did not fit; AddWithOptions, AddAllWithOptions and RoomWithOptions accept AddOptions{Data, CanMerge} to veto merging into chosen stacks; AddAt places into one specific slot without touching any other slot; AddAll and AddAllWithData add everything or nothing. Stacks with different Data never merge. Remove takes items from the last matching slot backwards. MoveTo moves a whole stack into an empty slot, merges it into a stack of the same item and equal Data as far as that stack has room, or swaps it otherwise; SplitTo copies Data when splitting into an empty slot; Transfer quick-moves a stack into another container preserving its Data. SetData and SetDataField update a slot's per-stack data with schema validation. Every operation that returns an error leaves all containers unchanged.
//
// # Equipment
//
// Equipment is a set of named slots, each accepting items whose ItemDef.Equip equals the slot's kind (two "ring" slots can share one kind). Equip takes one item (with its per-stack Data) from a container slot and returns the item it replaces (with its Data) to the container; Unequip returns the equipped item and its Data to a container. Both are all-or-nothing.
//
// # Atomic exchanges, recipes and crafting queues
//
// Exchange removes inputs (by item ID or by tag, with optional CompareSlots preference) from one or more From containers and places outputs into To containers (defaulting to From) all or nothing. Exchange.Plan dry-runs the transaction and reports exact missing inputs and outputs that do not fit without mutating any container.
//
// Book holds versioned YAML crafting recipes (RecipeFormatVersion = 1, parsed with ParseRecipes and written byte-identically with Book.Encode), supporting item or tag inputs, multiple outputs with optional per-stack data, station tags, craft times and unlock keys. Book.Craftable lists matching recipes and how many times each can be made.
//
// Queue tracks timed crafting orders stepped deterministically on the fixed loop (NewQueue + Step), or driven on the wall clock across app absences by idle.Jobs (NewRealtimeQueue / NewQueueWithJobs + Sync), with atomic input consumption, input refund on Cancel, atomic output delivery on Collect, and versioned snapshots (QueueStateVersion = 1).
//
// # Saving
//
// Container.Snapshot, Equipment.Snapshot and Queue.Snapshot return plain JSON-tagged values to store in a save slot alongside the rest of a game's state; Restore validates snapshots against the catalog and recipe book before replacing anything. RestoreContent applies a catalog's declared renames and retirements and returns a RestoreReport, and SavePart / SavePartContent wire into save.Game.
//
// Unless configured with an idle.Jobs wall clock on a real-time Queue, nothing in inventory reads the clock, spawns goroutines or keeps package-level state, so it is deterministic and safe to run on a headless server. A Container, Equipment or Queue is not safe for concurrent use.
package inventory
