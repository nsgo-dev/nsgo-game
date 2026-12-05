package cutscene

import "testing"

func TestRagdollTrackFormat(t *testing.T) {
	doc := []byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - start: 0s
        duration: 1s
        velocity: [0, 0, -1.5]
        easeIn: 100ms
        hold: true
`)
	if _, err := Parse(doc); err != nil {
		t.Fatalf("Parse ragdoll: %v", err)
	}
}

func TestRagdollTrackRejectsBuiltInFields(t *testing.T) {
	doc := []byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ragdoll\n    target: hips\n    clips:\n      - {start: 0s, duration: 1s, action: move3d}\n")
	if _, err := Parse(doc); err == nil {
		t.Fatal("ragdoll accepted actor action")
	}
}
