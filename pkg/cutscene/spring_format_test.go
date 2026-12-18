package cutscene_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
)

func TestSpringTrackRoundTrips(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 4s
tracks:
  - id: tail
    kind: spring
    root: tail0
    tip: tail3
    spring:
      stiffness: 1.5
      drag: 0.4
      gravity: [0, -1, 0]
      radius: 0.05
      wind: [0.3, 0, 0]
      colliders:
        - object: body
          radius: 0.55
          offset: [0, 0, 0]
    clips:
      - id: sway
        start: 0s
        duration: 4s
        easeIn: 200ms
        easeOut: 200ms
`
	c, err := cutscene.Parse([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	tr := c.Tracks[0]
	if len(c.Tracks) != 1 || tr.Kind != cutscene.TrackSpring || tr.Root != "tail0" || tr.Tip != "tail3" {
		t.Fatalf("spring track did not parse: %+v", c.Tracks)
	}
	if s := tr.Spring; s == nil || s.Stiffness != 1.5 || s.Drag != 0.4 || s.Radius != 0.05 || *s.Gravity != [3]float32{0, -1, 0} || *s.Wind != [3]float32{0.3, 0, 0} || len(s.Colliders) != 1 || s.Colliders[0].Object != "body" || s.Colliders[0].Radius != 0.55 {
		t.Fatalf("spring settings did not parse: %+v", tr.Spring)
	}
	encoded, err := cutscene.Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, []byte(source)) {
		t.Fatalf("Encode did not round-trip byte for byte:\n%s\n--- want ---\n%s", encoded, source)
	}
}

func TestParseRefusesBadSpringTracksWithPositions(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"
	const chain = "  - kind: spring\n    root: a\n    tip: b\n"
	const clip = "    clips:\n      - {start: 0s, duration: 1s}\n"
	for _, tc := range []struct {
		name, body, field string
	}{
		{"missing root", "  - kind: spring\n    tip: b\n    spring: {stiffness: 1}\n", "tracks[0].root"},
		{"missing tip", "  - kind: spring\n    root: a\n    spring: {stiffness: 1}\n", "tracks[0].tip"},
		{"root is tip", "  - kind: spring\n    root: a\n    tip: a\n    spring: {stiffness: 1}\n", "tracks[0].tip"},
		{"missing spring", chain + clip, "tracks[0].spring"},
		{"track target", "  - kind: spring\n    target: a\n    root: a\n    tip: b\n    spring: {stiffness: 1}\n", "tracks[0].target"},
		{"negative stiffness", chain + "    spring: {stiffness: -1}\n", "tracks[0].spring.stiffness"},
		{"drag above one", chain + "    spring: {drag: 2}\n", "tracks[0].spring.drag"},
		{"negative drag", chain + "    spring: {drag: -0.1}\n", "tracks[0].spring.drag"},
		{"negative radius", chain + "    spring: {radius: -1}\n", "tracks[0].spring.radius"},
		{"non-finite stiffness", chain + "    spring: {stiffness: .inf}\n", "tracks[0].spring.stiffness"},
		{"non-finite gravity", chain + "    spring: {gravity: [0, .nan, 0]}\n", "tracks[0].spring.gravity[1]"},
		{"non-finite wind", chain + "    spring: {wind: [.inf, 0, 0]}\n", "tracks[0].spring.wind[0]"},
		{"collider without object", chain + "    spring:\n      colliders:\n        - {radius: 1}\n", "tracks[0].spring.colliders[0].object"},
		{"negative collider radius", chain + "    spring:\n      colliders:\n        - {object: c, radius: -1}\n", "tracks[0].spring.colliders[0].radius"},
		{"non-finite collider offset", chain + "    spring:\n      colliders:\n        - {object: c, radius: 1, offset: [0, 0, .nan]}\n", "tracks[0].spring.colliders[0].offset[2]"},
		{"hold", chain + "    spring: {stiffness: 1}\n    clips:\n      - {start: 0s, duration: 1s, hold: true}\n", "tracks[0].clips[0]"},
		{"other clip field", chain + "    spring: {stiffness: 1}\n    clips:\n      - {start: 0s, duration: 1s, target: a}\n", "tracks[0].clips[0]"},
		{"blend too long", chain + "    spring: {stiffness: 1}\n    clips:\n      - {start: 0s, duration: 1s, easeIn: 800ms, easeOut: 800ms}\n", "tracks[0].clips[0].easeOut"},
		{"ik joints on a spring track", chain + "    upper: a\n    spring: {stiffness: 1}\n", "tracks[0].upper"},
		{"root on another kind", "  - kind: activation\n    target: a\n    root: a\n", "tracks[0].root"},
		{"tip on another kind", "  - kind: activation\n    target: a\n    tip: b\n", "tracks[0].tip"},
		{"spring on another kind", "  - kind: activation\n    target: a\n    spring: {stiffness: 1}\n", "tracks[0].spring"},
		{"mixed with 2D", "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n" + chain + "    spring: {stiffness: 1}\n", "tracks[1].kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.body)
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
}
