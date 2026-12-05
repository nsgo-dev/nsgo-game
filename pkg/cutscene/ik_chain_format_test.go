package cutscene_test

import (
	"github.com/nsgo-dev/game/pkg/cutscene"
	"strings"
	"testing"
)

func TestParseIKChainThreeJoints(t *testing.T) {
	_, err := cutscene.Parse([]byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n- kind: ik\n  chain: [a, b, c]\n  clips:\n  - start: 0s\n    duration: 1s\n    targetPos: [1, 0, 0]\n    pole: [0, 1, 0]\n"))
	if err != nil {
		t.Fatalf("parse chain: %v", err)
	}
}

func TestParseIKChainRejectsLongChain(t *testing.T) {
	_, err := cutscene.Parse([]byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n- kind: ik\n  chain: [a, b, c, d]\n  clips: []\n"))
	if err == nil || !strings.Contains(err.Error(), "longer than three") {
		t.Fatalf("expected long chain error, got %v", err)
	}
}
