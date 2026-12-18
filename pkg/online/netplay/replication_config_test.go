package netplay_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestReplicationConfigRoundTripAndDeterminism(t *testing.T) {
	doc := &netplay.ReplicationDocument{
		Version:    netplay.ReplicationConfigVersion,
		SpawnLimit: 64,
		Prefabs: []netplay.ReplicatedPrefab{
			{Kind: 2, Prefab: "crate"},
			{Kind: 1, Prefab: "soldier"},
		},
		Components: []netplay.ReplicatedComponent{
			{Name: "transform", Sync: netplay.SyncAlways, Interpolate: netplay.InterpolateLinear},
			{Name: "aim", Sync: netplay.SyncAlways, Owner: netplay.OwnerClient},
			{Name: "health", Sync: netplay.SyncOnChange, Every: 2},
		},
	}

	encoded, err := netplay.EncodeReplicationYAML(doc)
	if err != nil {
		t.Fatalf("EncodeReplicationYAML: %v", err)
	}
	if !bytes.HasPrefix(encoded, []byte(netplay.ReplicationSchemaComment+"\n")) {
		t.Fatalf("encoded YAML missing schema comment header:\n%s", encoded)
	}

	parsed, err := netplay.ParseReplicationYAML(encoded)
	if err != nil {
		t.Fatalf("ParseReplicationYAML: %v", err)
	}
	if parsed.Prefabs[0].Kind != 1 || parsed.Prefabs[1].Kind != 2 {
		t.Fatalf("prefabs not sorted by kind: %+v", parsed.Prefabs)
	}
	if parsed.Components[0].Name != "aim" || parsed.Components[1].Name != "health" || parsed.Components[2].Name != "transform" {
		t.Fatalf("components not sorted by name: %+v", parsed.Components)
	}

	reencoded, err := netplay.EncodeReplicationYAML(parsed)
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", reencoded, encoded)
	}

	cfg := parsed.ReplicatorConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("ReplicatorConfig.Validate: %v", err)
	}
	if cfg.SpawnLimit != 64 || cfg.Prefabs[1] != "soldier" || cfg.Prefabs[2] != "crate" {
		t.Fatalf("unexpected ReplicatorConfig: %+v", cfg)
	}
	if got, want := parsed.PrefabTableHash(), netplay.PrefabTableHash(cfg.Prefabs); got != want {
		t.Fatalf("PrefabTableHash mismatch: got %x, want %x", got, want)
	}
	if hOther := netplay.PrefabTableHash(map[uint16]string{1: "medic", 2: "crate"}); hOther == parsed.PrefabTableHash() {
		t.Fatal("PrefabTableHash collided for different prefab names")
	}
	if comp, ok := parsed.Component("aim"); !ok || comp.Owner != netplay.OwnerClient {
		t.Fatalf("Component(aim) = (%+v, %v), want owner=client", comp, ok)
	}
}

func TestReplicationConfigLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nprefabs:\n  - kind: 1\n    prefab: soldier\n    extra: true\n")
		_, err := netplay.ParseReplicationYAML(data)
		loaderrtest.Expect(t, err, "", 5)
	})
	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\nprefabs: []\n")
		_, err := netplay.ParseReplicationYAML(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
	t.Run("negative spawn limit", func(t *testing.T) {
		data := []byte("version: 1\nspawnLimit: -1\nprefabs: []\n")
		_, err := netplay.ParseReplicationYAML(data)
		loaderrtest.ExpectField(t, err, "", data, "spawnLimit")
	})
	t.Run("zero kind", func(t *testing.T) {
		data := []byte("version: 1\nprefabs:\n  - kind: 0\n    prefab: soldier\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 3)
		if e.Field != "prefabs[0].kind" {
			t.Errorf("Field = %q, want prefabs[0].kind", e.Field)
		}
	})
	t.Run("duplicate kind", func(t *testing.T) {
		data := []byte("version: 1\nprefabs:\n  - kind: 1\n    prefab: soldier\n  - kind: 1\n    prefab: crate\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 5)
		if e.Field != "prefabs[1].kind" {
			t.Errorf("Field = %q, want prefabs[1].kind", e.Field)
		}
	})
	t.Run("empty prefab name", func(t *testing.T) {
		data := []byte("version: 1\nprefabs:\n  - kind: 1\n    prefab: \"\"\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 4)
		if e.Field != "prefabs[0].prefab" {
			t.Errorf("Field = %q, want prefabs[0].prefab", e.Field)
		}
	})
	t.Run("duplicate component", func(t *testing.T) {
		data := []byte("version: 1\nprefabs:\n  - kind: 1\n    prefab: soldier\ncomponents:\n  - name: health\n  - name: health\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 7)
		if e.Field != "components[1].name" {
			t.Errorf("Field = %q, want components[1].name", e.Field)
		}
	})
	t.Run("unknown sync mode", func(t *testing.T) {
		data := []byte("version: 1\nprefabs: []\ncomponents:\n  - name: health\n    sync: maybe\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 5)
		if e.Field != "components[0].sync" {
			t.Errorf("Field = %q, want components[0].sync", e.Field)
		}
	})
	t.Run("unknown interpolation", func(t *testing.T) {
		data := []byte("version: 1\nprefabs: []\ncomponents:\n  - name: transform\n    interpolate: spline\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 5)
		if e.Field != "components[0].interpolate" {
			t.Errorf("Field = %q, want components[0].interpolate", e.Field)
		}
	})
	t.Run("unknown owner", func(t *testing.T) {
		data := []byte("version: 1\nprefabs: []\ncomponents:\n  - name: aim\n    owner: peer\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 5)
		if e.Field != "components[0].owner" {
			t.Errorf("Field = %q, want components[0].owner", e.Field)
		}
	})
	t.Run("second YAML document", func(t *testing.T) {
		data := []byte("version: 1\nprefabs: []\n---\nversion: 1\nprefabs: []\n")
		_, err := netplay.ParseReplicationYAML(data)
		loaderrtest.Expect(t, err, "", 3)
	})
	t.Run("missing prefabs", func(t *testing.T) {
		data := []byte("version: 1\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 1)
		if e.Field != "prefabs" {
			t.Errorf("Field = %q, want prefabs", e.Field)
		}
	})
	t.Run("empty document", func(t *testing.T) {
		_, err := netplay.ParseReplicationYAML(nil)
		loaderrtest.Expect(t, err, "", 0)
	})
	t.Run("whitespace prefab name", func(t *testing.T) {
		data := []byte("version: 1\nprefabs:\n  - kind: 1\n    prefab: \" soldier \"\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 4)
		if e.Field != "prefabs[0].prefab" {
			t.Errorf("Field = %q, want prefabs[0].prefab", e.Field)
		}
	})
	t.Run("whitespace component name", func(t *testing.T) {
		data := []byte("version: 1\nprefabs: []\ncomponents:\n  - name: \" health\"\n")
		_, err := netplay.ParseReplicationYAML(data)
		e := loaderrtest.Expect(t, err, "", 4)
		if e.Field != "components[0].name" {
			t.Errorf("Field = %q, want components[0].name", e.Field)
		}
	})
}

func TestPrefabTableHashStabilityAndDistinctness(t *testing.T) {
	a := map[uint16]string{1: "soldier", 2: "crate"}
	b := map[uint16]string{2: "crate", 1: "soldier"}
	swapped := map[uint16]string{1: "crate", 2: "soldier"}
	extra := map[uint16]string{1: "soldier", 2: "crate", 3: "turret"}
	empty := map[uint16]string{}

	ha := netplay.PrefabTableHash(a)
	if ha != netplay.PrefabTableHash(b) {
		t.Fatalf("PrefabTableHash not order-independent: %x != %x", ha, netplay.PrefabTableHash(b))
	}
	if ha == netplay.PrefabTableHash(swapped) {
		t.Fatal("PrefabTableHash collided on swapped kinds")
	}
	if ha == netplay.PrefabTableHash(extra) {
		t.Fatal("PrefabTableHash collided with extra entry")
	}
	if ha == netplay.PrefabTableHash(empty) {
		t.Fatal("PrefabTableHash collided with empty map")
	}
	if netplay.PrefabTableHash(nil) != netplay.PrefabTableHash(empty) {
		t.Fatal("PrefabTableHash(nil) != PrefabTableHash(empty)")
	}
}

func TestReplicationConfigFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*netplay.ReplicationDocument]{
		Decode: netplay.ParseReplicationYAML,
		Encode: netplay.EncodeReplicationYAML,
		Files:  []string{"testdata/*.replication.yaml"},
		Doc:    "online/netplay#replication",
	})
}
