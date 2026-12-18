package records_test

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/records"
)

// A Store versions each write, refuses a write against a stale version and hides records from readers their permission excludes.
func ExampleStore() {
	ctx := context.Background()
	store := records.New(func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) })

	save := records.Record{Owner: "ana", Collection: "saves", Key: "slot1", Value: json.RawMessage(`{"level":1}`), Read: records.OwnerRead}
	badge := records.Record{Owner: "ana", Collection: "saves", Key: "badge", Value: json.RawMessage(`"gold"`), Read: records.PublicRead}
	fmt.Println(store.Apply(ctx, records.Tx{Puts: []records.Put{{Record: save}, {Record: badge}}}))

	// A second write expects version 1; repeating it with the same expectation conflicts.
	save.Value = json.RawMessage(`{"level":2}`)
	fmt.Println(store.Apply(ctx, records.Tx{Puts: []records.Put{{Record: save, Expected: 1}}}))
	fmt.Println(store.Apply(ctx, records.Tx{Puts: []records.Put{{Record: save, Expected: 1}}}))

	r, _ := store.Get(ctx, "ana", "saves", "slot1", "ana")
	fmt.Println(r.Version, string(r.Value), r.Updated.Format(time.DateOnly))
	_, err := store.Get(ctx, "ana", "saves", "slot1", "ben")
	fmt.Println(err)
	for _, r := range store.List(ctx, "ana", "saves", "ben") {
		fmt.Println(r.Key, r.Version)
	}

	fmt.Println(store.Apply(ctx, records.Tx{Deletes: []records.Delete{{Owner: "ana", Collection: "saves", Key: "badge", Expected: records.AnyVersion}}}))
	_, err = store.Get(ctx, "ana", "saves", "badge", records.Server)
	fmt.Println(err)
	// Output:
	// <nil>
	// <nil>
	// records: version conflict
	// 2 {"level":2} 2026-01-02
	// records: permission denied
	// badge 1
	// <nil>
	// records: not found
}
