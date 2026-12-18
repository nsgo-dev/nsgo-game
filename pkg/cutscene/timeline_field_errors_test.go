package cutscene_test

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

var (
	registerFieldErrorKindOnce sync.Once
	errFieldErrorFactory       = errors.New("factory refused the live target")
	fieldErrorFactoryLoadErr   = loaderr.Errorf("level", "set custom.level below 3", "level %d needs a brighter scene", 3)
)

// ensureFieldErrorKindRegistered registers a custom track kind whose factory accepts every clip at load time and refuses it on the live target in the way custom.mode asks.
func ensureFieldErrorKindRegistered(t *testing.T) {
	t.Helper()
	var regErr error
	registerFieldErrorKindOnce.Do(func() {
		regErr = cutscene.RegisterTrackKind(cutscene.TrackKindSpec{
			Kind: "testfield.player",
			New: func(ctx cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) {
				ok := cutscene.TrackEvaluatorFunc(func(time.Duration, float64) {})
				if ctx.Target == nil {
					return ok, nil
				}
				switch ctx.Clip.Custom["mode"] {
				case "loaderr":
					return nil, fieldErrorFactoryLoadErr
				case "plain":
					return nil, errFieldErrorFactory
				case "nil":
					return nil, nil
				}
				return ok, nil
			},
		})
	})
	if regErr != nil {
		t.Fatalf("RegisterTrackKind: %v", regErr)
	}
}

func mustParseCutscene(t *testing.T, doc string) cutscene.Cutscene {
	t.Helper()
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func controlCutsceneYAML(paths ...string) string {
	var b strings.Builder
	b.WriteString("version: 2\nkind: timeline\nlength: 4s\ntracks:\n  - kind: control\n    clips:\n")
	for i, p := range paths {
		fmt.Fprintf(&b, "      - {start: %ds, duration: 1s, cutscene: %s}\n", i, p)
	}
	return b.String()
}

func ikCutsceneYAML(upper, lower, end, clip string) string {
	return fmt.Sprintf("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    upper: %s\n    lower: %s\n    end: %s\n    clips:\n      - %s\n", upper, lower, end, clip)
}

// innermostTimelineFieldError returns the deepest TimelineFieldError in err's chain, which for a nested cutscene is the refusal of the nested document itself.
func innermostTimelineFieldError(err error) *cutscene.TimelineFieldError {
	var last *cutscene.TimelineFieldError
	for e := err; e != nil; e = errors.Unwrap(e) {
		if fe, ok := e.(*cutscene.TimelineFieldError); ok {
			last = fe
		}
	}
	return last
}

func TestNewTimelinePlayerRefusalsCarryFieldPaths(t *testing.T) {
	ensureFieldErrorKindRegistered(t)

	const targetPos = "{start: 0s, duration: 1s, targetPos: [0, 0, 0], pole: [0, 0, 1]}"
	scaledRig := ikRigDoc()
	scaledRig.Layers[0].Objects[0].Children[0].ScaleY = f32(2)
	scaledBuilt, err := scenemodel.Build(scaledRig, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	depthFS := fstest.MapFS{}
	for i := 0; i <= cutscene.MaxNestingDepth+1; i++ {
		body := "version: 2\nkind: timeline\nlength: 2s\n"
		if i <= cutscene.MaxNestingDepth {
			body = controlCutsceneYAML(fmt.Sprintf("cutscenes/d%d.cutscene.yaml", i+1))
		}
		depthFS[fmt.Sprintf("cutscenes/d%d.cutscene.yaml", i)] = &fstest.MapFile{Data: []byte(body)}
	}
	dagFS := fstest.MapFS{}
	for level := range cutscene.MaxNestingDepth {
		next := fmt.Sprintf("cutscenes/lvl_%d.cutscene.yaml", level+1)
		dagFS[fmt.Sprintf("cutscenes/lvl_%d.cutscene.yaml", level)] = &fstest.MapFile{Data: []byte(controlCutsceneYAML(next, next, next))}
	}
	dagFS[fmt.Sprintf("cutscenes/lvl_%d.cutscene.yaml", cutscene.MaxNestingDepth)] = &fstest.MapFile{Data: []byte("version: 2\nkind: timeline\nlength: 1s\n")}

	nestedFS := fstest.MapFS{
		"cutscenes/a.cutscene.yaml":     {Data: []byte(controlCutsceneYAML("cutscenes/a.cutscene.yaml"))},
		"cutscenes/video.cutscene.yaml": {Data: []byte("version: 2\nkind: video\nsource: intro.mp4\n")},
		"cutscenes/ghost.cutscene.yaml": {Data: []byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: phantom\n")},
	}

	for _, tc := range []struct {
		name   string
		c      cutscene.Cutscene
		target cutscene.TimelineTarget
		field  string
		// msg is the exact error text; when empty, prefix must match instead.
		msg    string
		prefix string
		// innerField and innerMsg, when set, describe the deepest TimelineFieldError: the nested document's own refusal.
		innerField string
		innerMsg   string
		is         error
	}{
		{
			name:   "video cutscene",
			c:      cutscene.Cutscene{Version: 2, Kind: cutscene.KindVideo, Source: "intro.mp4"},
			target: cutscene.TimelineTarget{},
			field:  "kind",
			msg:    "cutscene: video cutscene cannot be played with TimelinePlayer",
		},
		{
			name: "nested cutscene invalid path",
			c: cutscene.Cutscene{
				Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second),
				Tracks: []cutscene.Track{{Kind: cutscene.TrackControl, Clips: []cutscene.Clip{{Duration: cutscene.Duration(time.Second), Cutscene: "../escape.cutscene.yaml"}}}},
			},
			target: cutscene.TimelineTarget{FS: fstest.MapFS{}},
			field:  "tracks[0].clips[0].cutscene",
			msg:    `cutscene: track 0 clip 0: invalid asset path "../escape.cutscene.yaml": must be a relative path without '..' traversal`,
		},
		{
			name:   "nested cutscene cycle",
			c:      mustParseCutscene(t, controlCutsceneYAML("cutscenes/a.cutscene.yaml")),
			target: cutscene.TimelineTarget{FS: nestedFS, CutscenePath: "cutscenes/a.cutscene.yaml"},
			field:  "tracks[0].clips[0].cutscene",
			msg:    "cutscene: track 0 clip 0: nested cutscene cycle detected (cutscenes/a.cutscene.yaml -> cutscenes/a.cutscene.yaml)",
		},
		{
			name:       "nested cutscene maximum depth",
			c:          mustParseCutscene(t, string(depthFS["cutscenes/d0.cutscene.yaml"].Data)),
			target:     cutscene.TimelineTarget{FS: depthFS, CutscenePath: "cutscenes/d0.cutscene.yaml"},
			field:      "tracks[0].clips[0].cutscene",
			prefix:     "cutscene: track 0 clip 0 (cutscenes/d1.cutscene.yaml): cutscene: track 0 clip 0 (cutscenes/d2.cutscene.yaml): ",
			innerField: "tracks[0].clips[0].cutscene",
			innerMsg:   fmt.Sprintf("cutscene: track 0 clip 0: nested cutscene %q exceeds maximum depth %d", fmt.Sprintf("cutscenes/d%d.cutscene.yaml", cutscene.MaxNestingDepth+1), cutscene.MaxNestingDepth),
		},
		{
			name:       "nested cutscene maximum total instances",
			c:          mustParseCutscene(t, string(dagFS["cutscenes/lvl_0.cutscene.yaml"].Data)),
			target:     cutscene.TimelineTarget{FS: dagFS, CutscenePath: "cutscenes/lvl_0.cutscene.yaml"},
			field:      "tracks[0].clips[0].cutscene",
			prefix:     "cutscene: track 0 clip 0 (cutscenes/lvl_1.cutscene.yaml): ",
			innerField: "tracks[0].clips[2].cutscene",
			innerMsg:   `cutscene: track 0 clip 2: nested cutscene "cutscenes/lvl_7.cutscene.yaml" exceeds maximum total nested instances (256)`,
		},
		{
			name:   "nested cutscene load",
			c:      mustParseCutscene(t, controlCutsceneYAML("cutscenes/missing.cutscene.yaml")),
			target: cutscene.TimelineTarget{FS: nestedFS},
			field:  "tracks[0].clips[0].cutscene",
			msg:    `cutscene: track 0 clip 0: read nested cutscene "cutscenes/missing.cutscene.yaml": open cutscenes/missing.cutscene.yaml: file does not exist`,
			is:     fs.ErrNotExist,
		},
		{
			name:   "nested cutscene not a timeline",
			c:      mustParseCutscene(t, controlCutsceneYAML("cutscenes/video.cutscene.yaml")),
			target: cutscene.TimelineTarget{FS: nestedFS},
			field:  "tracks[0].clips[0].cutscene",
			msg:    `cutscene: track 0 clip 0: nested cutscene "cutscenes/video.cutscene.yaml" must be a timeline cutscene`,
		},
		{
			name:       "nested cutscene refused by the scene",
			c:          mustParseCutscene(t, controlCutsceneYAML("cutscenes/ghost.cutscene.yaml")),
			target:     cutscene.TimelineTarget{FS: nestedFS, Doc: makeSceneForTracks()},
			field:      "tracks[0].clips[0].cutscene",
			msg:        `cutscene: track 0 clip 0 (cutscenes/ghost.cutscene.yaml): cutscene: track 0: scene has no actor object "phantom"`,
			innerField: "tracks[0].target",
			innerMsg:   `cutscene: track 0: scene has no actor object "phantom"`,
		},
		{
			name:   "animation load",
			c:      mustParseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: animation\n    target: knight\n    clips:\n      - {start: 0s, duration: 1s, animation: anims/missing.anim.yaml}\n"),
			target: cutscene.TimelineTarget{FS: fstest.MapFS{}, Doc: makeSceneForTracks()},
			field:  "tracks[0].clips[0].animation",
			msg:    `cutscene: track 0 clip 0: read animation "anims/missing.anim.yaml": open anims/missing.anim.yaml: file does not exist`,
			is:     fs.ErrNotExist,
		},
		{
			name:   "particles load",
			c:      mustParseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: control\n    clips:\n      - {start: 0s, duration: 1s, particles: fx/missing.particles.yaml}\n"),
			target: cutscene.TimelineTarget{FS: fstest.MapFS{}},
			field:  "tracks[0].clips[0].particles",
			msg:    `cutscene: track 0 clip 0: read particles "fx/missing.particles.yaml": open fx/missing.particles.yaml: file does not exist`,
			is:     fs.ErrNotExist,
		},
		{
			name:  "custom factory field error",
			c:     mustParseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: testfield.player\n    clips:\n      - {start: 0s, duration: 1s, custom: {mode: loaderr}}\n"),
			field: "tracks[0].clips[0].custom.level",
			msg:   "cutscene: track 0 clip 0 (testfield.player): " + fieldErrorFactoryLoadErr.Error(),
			is:    fieldErrorFactoryLoadErr,
		},
		{
			name:  "custom factory error",
			c:     mustParseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: testfield.player\n    clips:\n      - {start: 0s, duration: 1s, custom: {mode: plain}}\n"),
			field: "tracks[0].clips[0].custom",
			msg:   "cutscene: track 0 clip 0 (testfield.player): factory refused the live target",
			is:    errFieldErrorFactory,
		},
		{
			name:  "custom factory nil evaluator",
			c:     mustParseCutscene(t, "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: testfield.player\n    clips:\n      - {start: 0s, duration: 1s}\n      - {start: 1s, duration: 1s, custom: {mode: nil}}\n"),
			field: "tracks[0].clips[1].custom",
			msg:   "cutscene: track 0 clip 1 (testfield.player): factory returned nil evaluator",
		},
		{
			name:   "ik missing upper",
			c:      mustParseCutscene(t, ikCutsceneYAML("nowhere", "knee", "ankle", targetPos)),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].upper",
			msg:    `cutscene: track 0 (ik): 3D scene has no upper object "nowhere"`,
		},
		{
			name:   "ik missing lower",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "shin", "ankle", targetPos)),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].lower",
			msg:    `cutscene: track 0 (ik): 3D scene has no lower object "shin"`,
		},
		{
			name:   "ik missing end",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "toe", targetPos)),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].end",
			msg:    `cutscene: track 0 (ik): 3D scene has no end object "toe"`,
		},
		{
			name:   "ik lower not a child of upper",
			c:      mustParseCutscene(t, ikCutsceneYAML("pelvis", "knee", "ankle", targetPos)),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].lower",
			msg:    `cutscene: track 0 (ik): lower "knee" is not a child of upper "pelvis"`,
		},
		{
			name:   "ik end not a child of lower",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "goal", targetPos)),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].end",
			msg:    `cutscene: track 0 (ik): end "goal" is not a child of lower "knee"`,
		},
		{
			name:   "ik non-uniform upper scale",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", targetPos)),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: scaledBuilt}},
			field:  "tracks[0].upper",
			msg:    `cutscene: track 0 (ik): upper "hip" has non-uniform scale [1, 2, 1]; an ik chain's upper joint must scale every axis alike`,
		},
		{
			name:   "ik missing target",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", "{start: 0s, duration: 1s, target: nowhere, pole: [0, 0, 1]}")),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].clips[0].target",
			msg:    `cutscene: track 0 clip 0 (#0): 3D scene has no ik target "nowhere"`,
		},
		{
			name:   "ik target in its own chain",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", "{id: reach, start: 0s, duration: 1s, target: ankle, pole: [0, 0, 1]}")),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].clips[0].target",
			msg:    `cutscene: track 0 clip 0 (reach): ik target "ankle" is part of the chain it poses (at or below upper "hip")`,
		},
		{
			name:   "ik missing poleTarget",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", "{start: 0s, duration: 1s, target: goal, poleTarget: nowhere}")),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].clips[0].poleTarget",
			msg:    `cutscene: track 0 clip 0 (#0): 3D scene has no ik poleTarget "nowhere"`,
		},
		{
			name:   "ik poleTarget in its own chain",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", "{id: reach, start: 0s, duration: 1s, target: goal, poleTarget: knee}")),
			target: cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}},
			field:  "tracks[0].clips[0].poleTarget",
			msg:    `cutscene: track 0 clip 0 (reach): ik poleTarget "knee" is part of the chain it poses (at or below upper "hip")`,
		},
		{
			name:   "ik in a 2D scene",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", targetPos)),
			target: cutscene.TimelineTarget{Scene: floor1Scene(t)},
			field:  "tracks[0].kind",
			msg:    "cutscene: track 0 (ik): ik tracks are not valid in a 2D scene",
		},
		{
			name:   "ik in an old scene version",
			c:      mustParseCutscene(t, ikCutsceneYAML("hip", "knee", "ankle", targetPos)),
			target: cutscene.TimelineTarget{Doc: &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "world"}}}},
			field:  "tracks[0].kind",
			msg:    "cutscene: track 0 (ik): ik tracks require a version 4+ 3D scene, got scene version 2",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.NewTimelinePlayer(tc.c, tc.target)
			if err == nil {
				t.Fatal("NewTimelinePlayer succeeded, want a refusal")
			}
			if tc.msg != "" && err.Error() != tc.msg {
				t.Errorf("message = %q, want %q", err.Error(), tc.msg)
			}
			if tc.prefix != "" && !strings.HasPrefix(err.Error(), tc.prefix) {
				t.Errorf("message = %q, want prefix %q", err.Error(), tc.prefix)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("errors.Is(%v, %v) = false", err, tc.is)
			}
			var fieldErr *cutscene.TimelineFieldError
			if !errors.As(err, &fieldErr) {
				t.Fatalf("errors.As(%T) found no TimelineFieldError in %q", err, err)
			}
			if fieldErr.Field != tc.field {
				t.Errorf("TimelineFieldError.Field = %q, want %q", fieldErr.Field, tc.field)
			}
			var loadErr *loaderr.Error
			if !errors.As(err, &loadErr) || loadErr.Field != tc.field {
				t.Errorf("loaderr.Error = %#v, want field %q", loadErr, tc.field)
			}
			if tc.innerMsg != "" {
				inner := innermostTimelineFieldError(err)
				if inner == nil || inner.Field != tc.innerField || inner.Message != tc.innerMsg {
					t.Errorf("innermost TimelineFieldError = %#v, want field %q message %q", inner, tc.innerField, tc.innerMsg)
				}
			}
		})
	}
}
