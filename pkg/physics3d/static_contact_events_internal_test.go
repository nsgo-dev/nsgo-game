package physics3d

import (
	"reflect"
	"testing"
)

// TestActiveContactRecordFitsInlineMapValue keeps activeContactRecord within the 128 bytes Go stores inline in a map entry; a larger value is boxed, so every contact inserted into the per-step contact maps would allocate.
func TestActiveContactRecordFitsInlineMapValue(t *testing.T) {
	if size := reflect.TypeFor[activeContactRecord]().Size(); size > 128 {
		t.Fatalf("activeContactRecord is %d bytes, want at most 128", size)
	}
}
