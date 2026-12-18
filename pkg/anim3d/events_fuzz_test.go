package anim3d_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
)

func FuzzLoadEventsFromGLTFExtras(f *testing.F) {
	f.Add([]byte(`{"animations":[{"name":"Walk","extras":{"events":[{"time":0.1,"name":"footstep","tag":"left"},{"time":0.5,"name":"footstep","tag":"right"}]}}]}`))
	f.Add([]byte(`{"animations":[{"extras":{"nsgo_events":[{"time":0.25,"name":"swing","params":{"damage":10,"crit":true}}]}}]}`))
	f.Add([]byte(`{"animations":[{"name":"Idle","extras":null},{"name":"Run","extras":[1,2,3]}]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.CheckAlloc(t, "LoadEventsFromGLTFExtras", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			_, _ = anim3d.LoadEventsFromGLTFExtras(data)
		})
	})
}

func FuzzLoadEventsSidecar(f *testing.F) {
	f.Add([]byte(`{"version":1,"clips":{"Walk":[{"time":0.1,"name":"footstep","tag":"left"},{"time":0.5,"name":"footstep","tag":"right"}]}}`))
	f.Add([]byte(`{"version":1,"clips":{"Attack":[{"time":0.2,"name":"hit","params":{"dmg":5,"tag":"slash"}}]}}`))
	f.Add([]byte(`{"version":1,"clips":{}}`))
	f.Add([]byte(`{"version":2,"clips":{}}`))
	f.Add([]byte(`null`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			clips map[string][]anim3d.ClipEvent
			err   error
		)
		fuzztest.CheckAlloc(t, "LoadEventsSidecar", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			clips, err = anim3d.LoadEventsSidecar(data)
		})
		if err != nil {
			return
		}
		first, err := anim3d.MarshalEventsSidecar(clips)
		if err != nil {
			t.Fatalf("MarshalEventsSidecar of parsed sidecar failed: %v", err)
		}
		again, err := anim3d.LoadEventsSidecar(first)
		if err != nil {
			t.Fatalf("LoadEventsSidecar of marshaled output failed: %v\n%s", err, first)
		}
		second, err := anim3d.MarshalEventsSidecar(again)
		if err != nil {
			t.Fatalf("second MarshalEventsSidecar failed: %v", err)
		}
		if !bytes.Equal(first, second) {
			t.Fatalf("MarshalEventsSidecar non-deterministic:\n--- first ---\n%s\n--- second ---\n%s", first, second)
		}
	})
}
