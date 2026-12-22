package editor

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrNoClip is returned by animation edits when no clip is open.
var ErrNoClip = errors.New("editor: no animation clip is open")

// clipMeta is what a clip is besides its contents: the file it came from and the object it plays on.
type clipMeta struct {
	path   string
	target string
}

// Clip returns a copy of the animation clip open in the animation editor, or nil.
func (e *Editor) Clip() *resource.Animation {
	if e == nil || e.clip == nil {
		return nil
	}
	return cloneClip(e.clip)
}

// ClipPath returns the file the open clip was opened from or last saved to, or "".
func (e *Editor) ClipPath() string { return e.clipMeta.path }

// ClipTarget returns the ID of the object the open clip plays on: its tracks with an empty target drive it.
func (e *Editor) ClipTarget() string { return e.clipMeta.target }

// ClipError returns why the open clip cannot be previewed on the scene, such as a track naming an object the scene does not have, or nil.
func (e *Editor) ClipError() error { return e.clipErr }

// ClipLoading reports whether the animation panel is currently loading a clip.
func (e *Editor) ClipLoading() bool {
	return e != nil && e.clipLoading
}

// SetClipLoading sets the animation panel's loading state and notifies listeners.
func (e *Editor) SetClipLoading(loading bool) {
	if e == nil || e.clipLoading == loading {
		return
	}
	e.clipLoading = loading
	e.notify()
}

// NewClip opens a new, empty clip named name and length long that plays on the object target (the selected object when target is empty), as an undoable command.
func (e *Editor) NewClip(target, name string, length time.Duration) error {
	if e.playing {
		return ErrPlaying
	}
	target, err := e.clipTargetID(target)
	if err != nil {
		return err
	}
	if length <= 0 {
		return fmt.Errorf("editor: clip length %v must be positive", length)
	}
	clip := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Name: name, Length: float32(length.Seconds())}
	if err := e.checkClip(clip, target); err != nil {
		return err
	}
	e.swapClipWithSaved("New clip", clip, clipMeta{target: target}, nil, diskSnapshot{})
	return nil
}

// NewClipFromAsepriteTag creates and opens an animation clip from the named Aseprite tag on target's atlas (the selected object when target is empty), matching the tag's frames, exact durations and loop setting, as an undoable command.
func (e *Editor) NewClipFromAsepriteTag(target, tag string) error {
	if e.playing {
		return ErrPlaying
	}
	target, err := e.clipTargetID(target)
	if err != nil {
		return err
	}
	obj, _, _ := e.FindObject(target)
	if obj == nil || obj.Sprite == nil {
		return fmt.Errorf("editor: object %q has no sprite", target)
	}
	if e.Resolver == nil {
		return errors.New("editor: no asset resolver configured")
	}
	atlas, err := e.Resolver.Atlas(obj.Sprite.Atlas)
	if err != nil {
		return fmt.Errorf("editor: resolve atlas %q: %w", obj.Sprite.Atlas, err)
	}
	if atlas == nil {
		return fmt.Errorf("editor: atlas %q is nil", obj.Sprite.Atlas)
	}
	clip, err := animclip.FromAsepriteTag(atlas, tag)
	if err != nil {
		return err
	}
	if err := e.checkClip(clip, target); err != nil {
		return err
	}
	e.swapClipWithSaved("New clip from tag "+tag, clip, clipMeta{target: target}, nil, diskSnapshot{})
	return nil
}

// NewClipFromFrames creates and opens an animation clip on target (the selected object when target is empty) that steps through frames at fixed frame rate fps (frames per second), as an undoable command. When a resolver is configured, every frame must exist in target's atlas.
func (e *Editor) NewClipFromFrames(target, name string, frames []string, fps float64, loop bool) error {
	if e.playing {
		return ErrPlaying
	}
	target, err := e.clipTargetID(target)
	if err != nil {
		return err
	}
	obj, _, _ := e.FindObject(target)
	if obj == nil || obj.Sprite == nil {
		return fmt.Errorf("editor: object %q has no sprite", target)
	}
	if e.Resolver != nil {
		atlas, err := e.Resolver.Atlas(obj.Sprite.Atlas)
		if err != nil {
			return fmt.Errorf("editor: resolve atlas %q: %w", obj.Sprite.Atlas, err)
		}
		if atlas == nil {
			return fmt.Errorf("editor: atlas %q is nil", obj.Sprite.Atlas)
		}
		for _, fn := range frames {
			if _, ok := atlas.Frames[fn]; !ok {
				return fmt.Errorf("editor: atlas %q has no frame %q", obj.Sprite.Atlas, fn)
			}
		}
	}
	clip, err := animclip.FromFrames(name, frames, fps, loop)
	if err != nil {
		return err
	}
	if err := e.checkClip(clip, target); err != nil {
		return err
	}
	e.swapClipWithSaved("New sprite clip", clip, clipMeta{target: target}, nil, diskSnapshot{})
	return nil
}

// ClipTargetFrames returns the frames of target's sprite atlas in sorted order (using ClipTarget when target is empty), or nil when the object has no sprite or its atlas cannot be resolved.
func (e *Editor) ClipTargetFrames(target string) []AssetEntry {
	if e == nil || e.Resolver == nil {
		return nil
	}
	if target == "" {
		target = e.clipMeta.target
	}
	obj, _, _ := e.FindObject(target)
	if obj == nil || obj.Sprite == nil {
		return nil
	}
	atlas, err := e.Resolver.Atlas(obj.Sprite.Atlas)
	if err != nil || atlas == nil {
		return nil
	}
	names := make([]string, 0, len(atlas.Frames))
	for fn := range atlas.Frames {
		names = append(names, fn)
	}
	slices.Sort(names)
	out := make([]AssetEntry, 0, len(names))
	for _, fn := range names {
		out = append(out, AssetEntry{
			Atlas: obj.Sprite.Atlas,
			Frame: fn,
			Image: atlas.Image,
			Rect:  atlas.Frames[fn],
		})
	}
	return out
}

// ClipTargetAsepriteTags returns the sorted Aseprite tag names defined on target's sprite atlas (using ClipTarget when target is empty).
func (e *Editor) ClipTargetAsepriteTags(target string) []string {
	if e == nil || e.Resolver == nil {
		return nil
	}
	if target == "" {
		target = e.clipMeta.target
	}
	obj, _, _ := e.FindObject(target)
	if obj == nil || obj.Sprite == nil {
		return nil
	}
	atlas, err := e.Resolver.Atlas(obj.Sprite.Atlas)
	if err != nil || atlas == nil || len(atlas.Animations) == 0 {
		return nil
	}
	tags := make([]string, 0, len(atlas.Animations))
	for name := range atlas.Animations {
		tags = append(tags, name)
	}
	slices.Sort(tags)
	return tags
}

// ClipFrameEntry resolves the atlas entry (image and source rectangle) for frame on target's sprite atlas (using ClipTarget when target is empty), for rendering timeline frame thumbnails.
func (e *Editor) ClipFrameEntry(target, frame string) (AssetEntry, bool) {
	if e == nil || e.Resolver == nil || frame == "" {
		return AssetEntry{}, false
	}
	if target == "" {
		target = e.clipMeta.target
	}
	obj, _, _ := e.FindObject(target)
	if obj == nil || obj.Sprite == nil {
		return AssetEntry{}, false
	}
	atlas, err := e.Resolver.Atlas(obj.Sprite.Atlas)
	if err != nil || atlas == nil {
		return AssetEntry{}, false
	}
	rect, ok := atlas.Frames[frame]
	if !ok {
		return AssetEntry{}, false
	}
	return AssetEntry{
		Atlas: obj.Sprite.Atlas,
		Frame: frame,
		Image: atlas.Image,
		Rect:  rect,
	}, true
}

// OpenClipYAML parses data as an animation resource file, checks it against the component registry and opens it to play on target (the selected object when empty), as an undoable command.
func (e *Editor) OpenClipYAML(data []byte, target string) error {
	return e.openClip(data, "", target)
}

// OpenClipFile reads the animation resource file at path and opens it as OpenClipYAML does; the panel's Save Clip button, or SaveClipFile(ClipPath()), then writes back to path.
func (e *Editor) OpenClipFile(path, target string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return e.openClip(data, path, target)
}

func (e *Editor) openClip(data []byte, path, target string) error {
	if e.playing {
		return ErrPlaying
	}
	target, err := e.clipTargetID(target)
	if err != nil {
		return err
	}
	clip, err := resource.ParseAs[*resource.Animation](data)
	if err != nil {
		if path != "" {
			return fmt.Errorf("%s: %w", path, err)
		}
		return err
	}
	if err := e.checkClip(clip, target); err != nil {
		if path != "" {
			return fmt.Errorf("%s: %w", path, err)
		}
		return err
	}
	label := "Open clip"
	if path != "" {
		label += " " + path
	}
	saved, _ := resource.Encode(clip)
	var diskSnap diskSnapshot
	if path != "" {
		diskSnap = makeDiskSnapshot(path, data)
	}
	e.swapClipWithSaved(label, clip, clipMeta{path: path, target: target}, saved, diskSnap)
	return nil
}

// CloseClip closes the open clip as an undoable command.
func (e *Editor) CloseClip() error {
	if e.playing {
		return ErrPlaying
	}
	if e.clip == nil {
		return nil
	}
	e.swapClipWithSaved("Close clip", nil, clipMeta{}, nil, diskSnapshot{})
	return nil
}

// SaveClipYAML encodes the open clip as deterministic YAML.
func (e *Editor) SaveClipYAML() ([]byte, error) {
	if e.clip == nil {
		return nil, ErrNoClip
	}
	return resource.Encode(e.clip)
}

// SaveClipFile writes the open clip to path, replacing the file atomically, and remembers path as ClipPath.
func (e *Editor) SaveClipFile(path string) error {
	e.CancelFCurveDrag()
	if err := e.checkDiskConflict(DiskFileClip, path, e.disk.clipDisk); err != nil {
		return err
	}
	data, err := e.SaveClipYAML()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, data); err != nil {
		return err
	}
	e.clipMeta.path = path
	e.clipSaved = append([]byte(nil), data...)
	e.recordClipDiskSnapshot(path, data)
	e.filesRev++
	e.snapshotProjectTree()
	e.invalidateProjectIndex()
	e.Status = "Saved clip " + path
	e.notify()
	e.CheckProblems()
	return nil
}

// SetClipTarget makes the open clip play on the object id, as an undoable command.
func (e *Editor) SetClipTarget(id string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.clip == nil {
		return ErrNoClip
	}
	e.CancelFCurveDrag()
	if obj, _, _ := e.FindObject(id); obj == nil {
		return fmt.Errorf("editor: object %q not found", id)
	}
	if id == e.clipMeta.target {
		return nil
	}
	if err := e.checkClip(e.clip, id); err != nil {
		return err
	}
	before := e.clipMeta
	e.History.Execute(&clipCmd{ed: e, label: "Animate " + id, before: cloneClip(e.clip), after: cloneClip(e.clip), beforeMeta: &before, afterMeta: &clipMeta{path: before.path, target: id}, retarget: true})
	return nil
}

// SetClipName renames the open clip as an undoable command.
func (e *Editor) SetClipName(name string) error {
	return e.editClip("Rename clip", func(c *resource.Animation) error {
		c.Name = name
		return nil
	})
}

// SetClipLength sets the open clip's length as an undoable command. It refuses a length that would leave a key or event past the end.
func (e *Editor) SetClipLength(length time.Duration) error {
	if length <= 0 {
		return fmt.Errorf("editor: clip length %v must be positive", length)
	}
	return e.editClip("Set clip length", func(c *resource.Animation) error {
		c.Length = float32(length.Seconds())
		return nil
	})
}

// SetClipLoop sets whether the open clip loops, as an undoable command.
func (e *Editor) SetClipLoop(loop bool) error {
	return e.editClip("Set clip loop", func(c *resource.Animation) error {
		c.Loop = loop
		return nil
	})
}

// ClipTrack returns the index of the open clip's track for target and property, or -1.
func (e *Editor) ClipTrack(target, property string) int {
	if e.clip == nil {
		return -1
	}
	return findTrack(e.clip, target, property)
}

func findTrack(c *resource.Animation, target, property string) int {
	for i := range c.Tracks {
		if c.Tracks[i].Target == target && c.Tracks[i].Property == property {
			return i
		}
	}
	return -1
}

// checkClip checks c against the component registry (animclip.Check) and refuses two tracks that drive the same property of the same object when the clip plays on self, such as one with an empty target and one naming self, since the later would silently win in playback.
func (e *Editor) checkClip(c *resource.Animation, self string) error {
	if err := animclip.Check(c, e.components); err != nil {
		return err
	}
	type driven struct{ id, property string }
	seen := make(map[driven]int, len(c.Tracks))
	for i, tr := range c.Tracks {
		d := driven{tr.Target, tr.Property}
		if d.id == "" {
			d.id = self
		}
		if j, dup := seen[d]; dup {
			return fmt.Errorf("editor: tracks %d and %d both drive %q of object %q", j, i, d.property, d.id)
		}
		seen[d] = i
	}
	return nil
}

// KeyProperty keys property at time at with the value it has in the scene, as an undoable command: the object's own field, its sprite frame for "sprite.frame", or a component field's value with its registered default when unset. Target is an object ID, or empty for the clip's target; a track that names the clip's target explicitly is the same track as one left empty. A track is added for a property the clip does not key yet, and a key already at that time takes the new value. A bool property's new key holds its value until the next key (resource.InterpStep). It returns the track and key indexes.
func (e *Editor) KeyProperty(target, property string, at time.Duration) (track, key int, err error) {
	if e.clip == nil {
		return -1, -1, ErrNoClip
	}
	if target == e.clipMeta.target {
		target = ""
	}
	id := target
	if id == "" {
		id = e.clipMeta.target
	}
	obj, _, _ := e.FindObject(id)
	if obj == nil {
		return -1, -1, fmt.Errorf("editor: object %q not found", id)
	}
	p, err := animclip.Lookup(e.components, property)
	if err != nil {
		return -1, -1, err
	}
	if p.Kind == animclip.KindFrame {
		frame, err := p.GetFrame(obj)
		if err != nil {
			return -1, -1, err
		}
		return e.KeySpriteFrame(target, frame, at)
	}
	if p.Kind == animclip.KindColor {
		colorStr, err := p.GetColor(obj, e.components)
		if err != nil {
			return -1, -1, err
		}
		if colorStr == "" {
			colorStr = animclip.FormatColor(0xffffffff)
		}
		return e.KeyColor(target, property, colorStr, at)
	}
	v, err := p.Get(obj, e.components)
	if err != nil {
		return -1, -1, err
	}
	t, err := e.clipSeconds(at)
	if err != nil {
		return -1, -1, err
	}
	value := keyNumber(p, v)
	if e.playing {
		return -1, -1, ErrPlaying
	}
	e.CancelFCurveDrag()
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	track = findTrack(nextClip, target, property)
	if track < 0 && target == "" {
		// A track naming the clip's own object explicitly drives the same field as one with an empty target.
		track = findTrack(nextClip, e.clipMeta.target, property)
	}
	if track < 0 {
		nextClip.Tracks = append(nextClip.Tracks, resource.Track{Target: target, Property: property})
		track = len(nextClip.Tracks) - 1
	}
	tr := &nextClip.Tracks[track]
	key = slices.IndexFunc(tr.Keys, func(k resource.Key) bool { return k.Time == t })
	if key >= 0 {
		tr.Keys[key].Value = value
		recomputeAutoTangentsForTrack(tr, nextClip.Length, nextModes)
	} else {
		oldLen := len(tr.Keys)
		k := resource.Key{Time: t, Value: value}
		if p.Kind == animclip.KindBool {
			k.Interp = resource.InterpStep
		}
		key = insertKey(tr, k)
		nextModes = shiftFCurveModesOnInsert(nextModes, *tr, key, oldLen)
		clampTrackBezierHandles(tr)
		recomputeAutoTangentsForTrack(tr, nextClip.Length, nextModes)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return -1, -1, err
	}
	if !reflect.DeepEqual(beforeClip, nextClip) || !reflect.DeepEqual(beforeModes, nextModes) {
		e.History.Execute(&clipCmd{
			ed:          e,
			label:       "Key " + property,
			before:      beforeClip,
			after:       nextClip,
			hasModes:    true,
			beforeModes: beforeModes,
			afterModes:  nextModes,
		})
	}
	e.selectClipKey(track, key)
	return track, key, nil
}

// KeySpriteFrame keys the discrete sprite.frame property on target (empty for the clip's target) with atlas frame name frame at time at, as an undoable command. When a resolver is configured, frame must exist in target's atlas.
func (e *Editor) KeySpriteFrame(target, frame string, at time.Duration) (track, key int, err error) {
	if e.playing {
		return -1, -1, ErrPlaying
	}
	if e.clip == nil {
		return -1, -1, ErrNoClip
	}
	if frame == "" {
		return -1, -1, errors.New("editor: sprite frame name must not be empty")
	}
	if target == e.clipMeta.target {
		target = ""
	}
	id := target
	if id == "" {
		id = e.clipMeta.target
	}
	obj, _, _ := e.FindObject(id)
	if obj == nil {
		return -1, -1, fmt.Errorf("editor: object %q not found", id)
	}
	if obj.Sprite == nil {
		return -1, -1, fmt.Errorf("editor: object %q has no sprite", id)
	}
	if err := e.checkAtlasFrame(obj.Sprite.Atlas, frame); err != nil {
		return -1, -1, err
	}
	t, err := e.clipSeconds(at)
	if err != nil {
		return -1, -1, err
	}
	err = e.editClip("Key "+animclip.PropertySpriteFrame, func(c *resource.Animation) error {
		track = findTrack(c, target, animclip.PropertySpriteFrame)
		if track < 0 && target == "" {
			track = findTrack(c, e.clipMeta.target, animclip.PropertySpriteFrame)
		}
		if track < 0 {
			c.Tracks = append(c.Tracks, resource.Track{Target: target, Property: animclip.PropertySpriteFrame})
			track = len(c.Tracks) - 1
		}
		tr := &c.Tracks[track]
		key = slices.IndexFunc(tr.Frames, func(k resource.FrameKey) bool { return k.Time == t })
		if key >= 0 {
			tr.Frames[key].Frame = frame
			return nil
		}
		key = insertFrameKey(tr, resource.FrameKey{Time: t, Frame: frame})
		return nil
	})
	if err != nil {
		return -1, -1, err
	}
	e.selectClipKey(track, key)
	return track, key, nil
}

// SetKeyFrame sets the atlas frame name of key key on sprite.frame track track as an undoable command.
func (e *Editor) SetKeyFrame(track, key int, frame string) error {
	if frame == "" {
		return errors.New("editor: sprite frame name must not be empty")
	}
	return e.editKey("Set key frame", track, key, func(c *resource.Animation, tr *resource.Track) error {
		if !tr.IsFrameTrack() {
			return fmt.Errorf("editor: track %q holds numbers, not sprite frames", tr.Property)
		}
		id := tr.Target
		if id == "" {
			id = e.clipMeta.target
		}
		if obj, _, _ := e.FindObject(id); obj != nil && obj.Sprite != nil {
			if err := e.checkAtlasFrame(obj.Sprite.Atlas, frame); err != nil {
				return err
			}
		}
		tr.Frames[key].Frame = frame
		return nil
	})
}

// FrameDuration returns how long frame key key on track track stays visible before the next frame key (or the end of the clip for the last frame key).
func (e *Editor) FrameDuration(track, key int) (time.Duration, bool) {
	if e == nil || e.clip == nil || track < 0 || track >= len(e.clip.Tracks) {
		return 0, false
	}
	tr := &e.clip.Tracks[track]
	if !tr.IsFrameTrack() || key < 0 || key >= len(tr.Frames) {
		return 0, false
	}
	start := animclip.Seconds(tr.Frames[key].Time)
	end := animclip.Seconds(e.clip.Length)
	if key+1 < len(tr.Frames) {
		end = animclip.Seconds(tr.Frames[key+1].Time)
	}
	return max(end-start, 0), true
}

// SetFrameDuration sets the duration that frame key key on sprite.frame track track holds before the next frame (or the clip's end), shifting subsequent frame keys and adjusting the clip's length accordingly, as an undoable command.
func (e *Editor) SetFrameDuration(track, key int, dur time.Duration) error {
	if dur <= 0 {
		return fmt.Errorf("editor: frame duration %v must be positive", dur)
	}
	return e.editKey("Set frame duration", track, key, func(c *resource.Animation, tr *resource.Track) error {
		if !tr.IsFrameTrack() {
			return fmt.Errorf("editor: track %q holds numbers, not sprite frames", tr.Property)
		}
		start := animclip.Seconds(tr.Frames[key].Time)
		oldEnd := animclip.Seconds(c.Length)
		if key+1 < len(tr.Frames) {
			oldEnd = animclip.Seconds(tr.Frames[key+1].Time)
		}
		delta := dur - (oldEnd - start)
		if delta == 0 {
			return nil
		}
		for j := key + 1; j < len(tr.Frames); j++ {
			next := animclip.Seconds(tr.Frames[j].Time) + delta
			tr.Frames[j].Time = float32(next.Seconds())
		}
		newLen := animclip.Seconds(c.Length) + delta
		minLen := start + dur
		if key+1 < len(tr.Frames) {
			minLen = max(minLen, animclip.Seconds(tr.Frames[len(tr.Frames)-1].Time))
		}
		for ti := range c.Tracks {
			if ti == track {
				continue
			}
			otr := &c.Tracks[ti]
			if n := trackKeyLen(*otr); n > 0 {
				minLen = max(minLen, animclip.Seconds(trackKeyTime(*otr, n-1)))
			}
		}
		for _, ev := range c.Events {
			minLen = max(minLen, animclip.Seconds(ev.Time))
		}
		for _, sk := range c.Sounds {
			minLen = max(minLen, animclip.Seconds(sk.Time))
		}
		for _, ck := range c.Clips {
			minLen = max(minLen, animclip.Seconds(ck.Time))
		}
		if newLen < minLen {
			newLen = minLen
		}
		c.Length = float32(newLen.Seconds())
		return nil
	})
}

func (e *Editor) checkAtlasFrame(atlasName, frame string) error {
	if e.Resolver == nil {
		return nil
	}
	atlas, err := e.Resolver.Atlas(atlasName)
	if err != nil {
		return fmt.Errorf("editor: resolve atlas %q: %w", atlasName, err)
	}
	if atlas == nil {
		return fmt.Errorf("editor: atlas %q is nil", atlasName)
	}
	if _, ok := atlas.Frames[frame]; !ok {
		return fmt.Errorf("editor: atlas %q has no frame %q", atlasName, frame)
	}
	return nil
}

// KeyColor keys a color property (such as "tint" or a registered FieldColor component field) on target (empty for the clip's target) with CSS color color at time at, as an undoable command.
func (e *Editor) KeyColor(target, property, color string, at time.Duration) (track, key int, err error) {
	if e.playing {
		return -1, -1, ErrPlaying
	}
	if e.clip == nil {
		return -1, -1, ErrNoClip
	}
	if target == e.clipMeta.target {
		target = ""
	}
	id := target
	if id == "" {
		id = e.clipMeta.target
	}
	if obj, _, _ := e.FindObject(id); obj == nil {
		return -1, -1, fmt.Errorf("editor: object %q not found", id)
	}
	p, err := animclip.Lookup(e.components, property)
	if err != nil {
		return -1, -1, err
	}
	if err := p.CheckColor(color); err != nil {
		return -1, -1, err
	}
	t, err := e.clipSeconds(at)
	if err != nil {
		return -1, -1, err
	}
	err = e.editClip("Key "+property, func(c *resource.Animation) error {
		track = findTrack(c, target, property)
		if track < 0 && target == "" {
			track = findTrack(c, e.clipMeta.target, property)
		}
		if track < 0 {
			c.Tracks = append(c.Tracks, resource.Track{Target: target, Property: property})
			track = len(c.Tracks) - 1
		}
		tr := &c.Tracks[track]
		key = slices.IndexFunc(tr.Colors, func(k resource.ColorKey) bool { return k.Time == t })
		if key >= 0 {
			tr.Colors[key].Color = color
			return nil
		}
		key = insertColorKey(tr, resource.ColorKey{Time: t, Color: color})
		return nil
	})
	if err != nil {
		return -1, -1, err
	}
	e.selectClipKey(track, key)
	return track, key, nil
}

// SetKeyColor sets the CSS color of key key on color track track as an undoable command.
func (e *Editor) SetKeyColor(track, key int, color string) error {
	if _, err := csscolor.Parse(color); err != nil {
		return fmt.Errorf("editor: invalid color %q: %w", color, err)
	}
	return e.editKey("Set key color", track, key, func(c *resource.Animation, tr *resource.Track) error {
		if !tr.IsColorTrack() {
			return fmt.Errorf("editor: track %q does not hold colors", tr.Property)
		}
		tr.Colors[key].Color = color
		return nil
	})
}

// SetKeyValue sets the value of key key on track track as an undoable command. The value must suit the track's property: 0 or 1 for a bool, a whole number for an int, inside the range.
func (e *Editor) SetKeyValue(track, key int, value float64) error {
	return e.editKey("Set key value", track, key, func(c *resource.Animation, tr *resource.Track) error {
		if tr.IsFrameTrack() {
			return fmt.Errorf("editor: track %q holds discrete sprite frames; use SetKeyFrame", tr.Property)
		}
		if tr.IsColorTrack() {
			return fmt.Errorf("editor: track %q holds colors; use SetKeyColor", tr.Property)
		}
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("editor: key value %v must be finite", value)
		}
		p, err := animclip.Lookup(e.components, tr.Property)
		if err != nil {
			return err
		}
		tr.Keys[key].Value = keyNumber(p, value)
		recomputeAutoTangentsForTrack(tr, c.Length, e.fcurve.modes)
		return nil
	})
}

// SetKeyInterp sets how key key on track track moves to the next key, as an undoable command.
// Switching a numeric key to resource.InterpBezier initializes smooth Auto cubic Bezier tangents when its handles (or the following key's incoming handle) are unset.
// Switching away from resource.InterpBezier clears any inactive handles so non-Bezier keys never retain dead tangent fields.
func (e *Editor) SetKeyInterp(track, key int, interp resource.Interp) error {
	if e == nil {
		return ErrNoClip
	}
	if interp != "" && !interp.Valid() {
		return fmt.Errorf("editor: unknown interpolation %q", interp)
	}
	if e.playing {
		return ErrPlaying
	}
	if e.clip == nil {
		return ErrNoClip
	}
	e.CancelFCurveDrag()
	if track < 0 || track >= len(e.clip.Tracks) {
		return fmt.Errorf("editor: clip has no track %d", track)
	}
	origTr := &e.clip.Tracks[track]
	if key < 0 || key >= trackKeyLen(*origTr) {
		return fmt.Errorf("editor: track %q has no key %d", origTr.Property, key)
	}
	if origTr.IsFrameTrack() {
		return fmt.Errorf("editor: track %q steps discretely without interpolation", origTr.Property)
	}
	if interp == resource.InterpLinear {
		interp = ""
	}
	if origTr.IsColorTrack() {
		if interp == resource.InterpBezier {
			return fmt.Errorf("editor: color track %q does not support bezier interpolation", origTr.Property)
		}
		return e.editKey("Set key interpolation", track, key, func(c *resource.Animation, tr *resource.Track) error {
			tr.Colors[key].Interp = interp
			return nil
		})
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	tr := &nextClip.Tracks[track]
	nextModes = e.applyKeyInterpToTrack(tr, key, nextClip.Length, interp, nextModes)
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) && reflect.DeepEqual(beforeModes, nextModes) {
		return nil
	}
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Set key interpolation",
		before:      beforeClip,
		after:       nextClip,
		hasModes:    true,
		beforeModes: beforeModes,
		afterModes:  nextModes,
	})
	return nil
}

// MoveKey moves key key on track track to time to, as an undoable command, and returns the key's index after the track's keys are put back in time order. It refuses a time outside the clip or one another key on the track already has.
func (e *Editor) MoveKey(track, key int, to time.Duration) (int, error) {
	if e == nil || e.clip == nil {
		return -1, ErrNoClip
	}
	if e.playing {
		return -1, ErrPlaying
	}
	t, err := e.clipSeconds(to)
	if err != nil {
		return -1, err
	}
	e.CancelFCurveDrag()
	if track < 0 || track >= len(e.clip.Tracks) {
		return -1, fmt.Errorf("editor: clip has no track %d", track)
	}
	origTr := &e.clip.Tracks[track]
	if key < 0 || key >= trackKeyLen(*origTr) {
		return -1, fmt.Errorf("editor: track %q has no key %d", origTr.Property, key)
	}
	if origTr.IsFrameTrack() || origTr.IsColorTrack() {
		moved := key
		err = e.editKey("Move key", track, key, func(c *resource.Animation, tr *resource.Track) error {
			if tr.IsFrameTrack() {
				for i, k := range tr.Frames {
					if i != key && k.Time == t {
						return fmt.Errorf("editor: track %q already has a key at %vs", tr.Property, t)
					}
				}
				k := tr.Frames[key]
				k.Time = t
				tr.Frames = slices.Delete(tr.Frames, key, key+1)
				moved = insertFrameKey(tr, k)
				return nil
			}
			for i, k := range tr.Colors {
				if i != key && k.Time == t {
					return fmt.Errorf("editor: track %q already has a key at %vs", tr.Property, t)
				}
			}
			k := tr.Colors[key]
			k.Time = t
			tr.Colors = slices.Delete(tr.Colors, key, key+1)
			moved = insertColorKey(tr, k)
			return nil
		})
		if err != nil {
			return -1, err
		}
		e.selectClipKey(track, moved)
		return moved, nil
	}
	for i, k := range origTr.Keys {
		if i != key && k.Time == t {
			return -1, fmt.Errorf("editor: track %q already has a key at %vs", origTr.Property, t)
		}
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	beforeSel := slices.Clone(e.fcurve.selKeys)
	beforeSelKey := e.selKey
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	tr := &nextClip.Tracks[track]
	k := tr.Keys[key]
	k.Time = t
	tr.Keys = slices.Delete(tr.Keys, key, key+1)
	moved := insertKey(tr, k)
	nextModes = remapFCurveModesOnMove(nextModes, *tr, key, moved, len(tr.Keys))
	clampTrackBezierHandles(tr)
	recomputeAutoTangentsForTrack(tr, nextClip.Length, nextModes)
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return -1, err
	}
	afterSel := []FCurveKeyRef{{Track: track, Key: moved}}
	afterSelKey := clipKeyRef{track: track, key: moved}
	if !reflect.DeepEqual(beforeClip, nextClip) || !reflect.DeepEqual(beforeModes, nextModes) {
		e.History.Execute(&clipCmd{
			ed:           e,
			label:        "Move key",
			before:       beforeClip,
			after:        nextClip,
			hasModes:     true,
			beforeModes:  beforeModes,
			afterModes:   nextModes,
			hasSel:       true,
			beforeSel:    beforeSel,
			afterSel:     afterSel,
			beforeSelKey: beforeSelKey,
			afterSelKey:  afterSelKey,
		})
	} else {
		e.selectClipKey(track, moved)
	}
	return moved, nil
}

// DeleteKey deletes key key on track track as an undoable command; deleting a track's last key removes the track.
func (e *Editor) DeleteKey(track, key int) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	if track < 0 || track >= len(e.clip.Tracks) {
		return fmt.Errorf("editor: clip has no track %d", track)
	}
	origTr := &e.clip.Tracks[track]
	if key < 0 || key >= trackKeyLen(*origTr) {
		return fmt.Errorf("editor: track %q has no key %d", origTr.Property, key)
	}
	if origTr.IsFrameTrack() || origTr.IsColorTrack() {
		err := e.editKey("Delete key", track, key, func(c *resource.Animation, tr *resource.Track) error {
			if tr.IsFrameTrack() {
				tr.Frames = slices.Delete(tr.Frames, key, key+1)
				if len(tr.Frames) == 0 {
					c.Tracks = slices.Delete(c.Tracks, track, track+1)
				}
				return nil
			}
			tr.Colors = slices.Delete(tr.Colors, key, key+1)
			if len(tr.Colors) == 0 {
				c.Tracks = slices.Delete(c.Tracks, track, track+1)
			}
			return nil
		})
		if err == nil {
			e.selKey = clipKeyRef{-1, -1}
			e.fcurve.selKeys = nil
		}
		return err
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	beforeHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)
	beforeSel := slices.Clone(e.fcurve.selKeys)
	beforeSelKey := e.selKey
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	nextHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)
	tr := &nextClip.Tracks[track]
	removedTrack := *tr
	oldLen := len(tr.Keys)
	tr.Keys = slices.Delete(tr.Keys, key, key+1)
	if len(tr.Keys) == 0 {
		nextClip.Tracks = slices.Delete(nextClip.Tracks, track, track+1)
		deleteFCurveModesForTrack(nextModes, removedTrack)
		delete(nextHidden, fcurveTrackID(removedTrack))
	} else {
		nextModes = shiftFCurveModesOnDelete(nextModes, *tr, key, oldLen)
		clampTrackBezierHandles(tr)
		recomputeAutoTangentsForTrack(tr, nextClip.Length, nextModes)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	e.History.Execute(&clipCmd{
		ed:           e,
		label:        "Delete key",
		before:       beforeClip,
		after:        nextClip,
		hasModes:     true,
		beforeModes:  beforeModes,
		afterModes:   nextModes,
		hasHidden:    true,
		beforeHidden: beforeHidden,
		afterHidden:  nextHidden,
		hasSel:       true,
		beforeSel:    beforeSel,
		afterSel:     nil,
		beforeSelKey: beforeSelKey,
		afterSelKey:  clipKeyRef{-1, -1},
	})
	return nil
}

// RemoveClipTrack removes track track and all its keys from the open clip as an undoable command.
func (e *Editor) RemoveClipTrack(track int) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	if track < 0 || track >= len(e.clip.Tracks) {
		return fmt.Errorf("editor: clip has no track %d", track)
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	beforeHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)
	beforeSel := slices.Clone(e.fcurve.selKeys)
	beforeSelKey := e.selKey
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	nextHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)
	removedTrack := nextClip.Tracks[track]
	nextClip.Tracks = slices.Delete(nextClip.Tracks, track, track+1)
	deleteFCurveModesForTrack(nextModes, removedTrack)
	delete(nextHidden, fcurveTrackID(removedTrack))
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	e.History.Execute(&clipCmd{
		ed:           e,
		label:        "Remove track",
		before:       beforeClip,
		after:        nextClip,
		hasModes:     true,
		beforeModes:  beforeModes,
		afterModes:   nextModes,
		hasHidden:    true,
		beforeHidden: beforeHidden,
		afterHidden:  nextHidden,
		hasSel:       true,
		beforeSel:    beforeSel,
		afterSel:     nil,
		beforeSelKey: beforeSelKey,
		afterSelKey:  clipKeyRef{-1, -1},
	})
	return nil
}

// AddClipEvent adds an event named name at time at to the open clip, after any events already at that time, as an undoable command.
func (e *Editor) AddClipEvent(at time.Duration, name string) error {
	t, err := e.clipSeconds(at)
	if err != nil {
		return err
	}
	return e.editClip("Add event "+name, func(c *resource.Animation) error {
		i, _ := slices.BinarySearchFunc(c.Events, t, func(ev resource.Event, t float32) int {
			if ev.Time <= t {
				return -1
			}
			return 1
		})
		c.Events = slices.Insert(c.Events, i, resource.Event{Time: t, Name: name})
		return nil
	})
}

// DeleteClipEvent deletes event i of the open clip as an undoable command.
func (e *Editor) DeleteClipEvent(i int) error {
	return e.editClip("Delete event", func(c *resource.Animation) error {
		if i < 0 || i >= len(c.Events) {
			return fmt.Errorf("editor: clip has no event %d", i)
		}
		c.Events = slices.Delete(c.Events, i, i+1)
		return nil
	})
}

// SetClipEventArgs replaces the scalar argument map of event i on the open clip as an undoable command.
func (e *Editor) SetClipEventArgs(i int, args map[string]any) error {
	return e.editClip("Set event args", func(c *resource.Animation) error {
		if i < 0 || i >= len(c.Events) {
			return fmt.Errorf("editor: clip has no event %d", i)
		}
		if len(args) == 0 {
			c.Events[i].Args = nil
			return nil
		}
		c.Events[i].Args = maps.Clone(args)
		return nil
	})
}

// AddClipSound adds a sound key playing soundPath at time at to the open clip, in non-decreasing time order, as an undoable command.
func (e *Editor) AddClipSound(at time.Duration, soundPath string) error {
	t, err := e.clipSeconds(at)
	if err != nil {
		return err
	}
	return e.editClip("Add sound "+soundPath, func(c *resource.Animation) error {
		i, _ := slices.BinarySearchFunc(c.Sounds, t, func(sk resource.SoundKey, t float32) int {
			if sk.Time <= t {
				return -1
			}
			return 1
		})
		c.Sounds = slices.Insert(c.Sounds, i, resource.SoundKey{Time: t, Sound: soundPath})
		return nil
	})
}

// DeleteClipSound deletes sound key i of the open clip as an undoable command.
func (e *Editor) DeleteClipSound(i int) error {
	return e.editClip("Delete sound", func(c *resource.Animation) error {
		if i < 0 || i >= len(c.Sounds) {
			return fmt.Errorf("editor: clip has no sound %d", i)
		}
		c.Sounds = slices.Delete(c.Sounds, i, i+1)
		return nil
	})
}

// AddClipNested adds a nested clip key starting clipPath on target (empty for the clip's own target) at time at to the open clip, as an undoable command.
func (e *Editor) AddClipNested(at time.Duration, target, clipPath string) error {
	t, err := e.clipSeconds(at)
	if err != nil {
		return err
	}
	return e.editClip("Add nested clip "+clipPath, func(c *resource.Animation) error {
		i, _ := slices.BinarySearchFunc(c.Clips, t, func(ck resource.ClipKey, t float32) int {
			if ck.Time <= t {
				return -1
			}
			return 1
		})
		c.Clips = slices.Insert(c.Clips, i, resource.ClipKey{Time: t, Target: target, Clip: clipPath})
		return nil
	})
}

// DeleteClipNested deletes nested clip key i of the open clip as an undoable command.
func (e *Editor) DeleteClipNested(i int) error {
	return e.editClip("Delete nested clip", func(c *resource.Animation) error {
		if i < 0 || i >= len(c.Clips) {
			return fmt.Errorf("editor: clip has no nested clip %d", i)
		}
		c.Clips = slices.Delete(c.Clips, i, i+1)
		return nil
	})
}

// clipKeyRef names a key of the open clip by track and key index.
type clipKeyRef struct{ track, key int }

// SelectedClipKey returns the key selected in the animation editor and whether one is.
func (e *Editor) SelectedClipKey() (track, key int, ok bool) {
	r := e.selKey
	if e.clip == nil || r.track < 0 || r.track >= len(e.clip.Tracks) || r.key < 0 || r.key >= trackKeyLen(e.clip.Tracks[r.track]) {
		return -1, -1, false
	}
	return r.track, r.key, true
}

// SelectClipKey selects key key on track track in the animation editor; an index out of range clears the selection.
func (e *Editor) SelectClipKey(track, key int) {
	e.selectClipKey(track, key)
	e.notify()
}

func (e *Editor) selectClipKey(track, key int) {
	e.selKey = clipKeyRef{track, key}
	if _, _, ok := e.SelectedClipKey(); !ok {
		e.selKey = clipKeyRef{-1, -1}
		e.fcurve.selKeys = nil
		return
	}
	if e.validNumericKey(track, key) {
		e.fcurve.selKeys = []FCurveKeyRef{{Track: track, Key: key}}
	} else {
		e.fcurve.selKeys = nil
	}
}

// ClipTime returns the animation editor's playhead.
func (e *Editor) ClipTime() time.Duration { return e.clipTime }

// SeekClip moves the playhead to at, clamped to the clip, and shows the scene posed by the clip there.
func (e *Editor) SeekClip(at time.Duration) {
	if e.clip == nil {
		return
	}
	e.clipTime = clampDuration(at, animclip.Seconds(e.clip.Length))
	if e.clipPlayer != nil {
		e.clipPlayer.Seek(e.clipTime)
	}
	e.notify()
}

// ClipPlaying reports whether the animation editor is playing the clip.
func (e *Editor) ClipPlaying() bool { return e.clipPlaying }

// PlayClip plays the open clip on the scene from the playhead (from the start when a clip that does not loop is at its end). With a scope attached (EditorView or AttachScope) a gameloop.Loop at PlayRate advances it; otherwise call StepClip.
func (e *Editor) PlayClip() error {
	if e.playing {
		return ErrPlaying
	}
	if e.clip == nil {
		return ErrNoClip
	}
	if e.clipPlayer == nil {
		if e.clipErr != nil {
			return e.clipErr
		}
		return errors.New("editor: the clip cannot be previewed on this scene")
	}
	if e.clipPlaying {
		return nil
	}
	if !e.clip.Loop && e.clipTime >= e.clipPlayer.Length() {
		e.clipTime = 0
		e.clipPlayer.Seek(0)
	}
	e.clipPlaying = true
	e.clipPlayer.Play()
	if e.scope != nil {
		loop := &gameloop.Loop{
			Rate:   e.PlayRate,
			Update: e.StepClip,
		}
		e.scope.Run(func() {
			e.clipStop = loop.Run(e.scope)
		})
	}
	e.Status = "Playing clip"
	e.notify()
	return nil
}

// PauseClip stops clip playback at the playhead.
func (e *Editor) PauseClip() {
	if !e.clipPlaying {
		return
	}
	e.stopClipLoop()
	e.Status = "Paused clip"
	e.notify()
}

func (e *Editor) stopClipLoop() {
	e.clipPlaying = false
	if e.clipStop != nil {
		e.clipStop()
		e.clipStop = nil
	}
	if e.clipPlayer != nil {
		e.clipPlayer.Pause()
	}
}

// StepClip advances clip playback by dt, as the loop PlayClip starts does on every fixed step. A clip that does not loop pauses at its end.
func (e *Editor) StepClip(dt time.Duration) {
	if !e.clipPlaying || e.clipPlayer == nil {
		return
	}
	e.clipPlayer.Update(dt)
	e.clipTime = e.clipPlayer.Time()
	// Done rather than Playing, so nested clips that run past the clip's end finish playing in the preview.
	if e.clipPlayer.Done() {
		e.stopClipLoop()
		e.Status = "Clip ended"
	}
	e.notify()
}

// refreshClipPreview rebuilds the scene the viewport shows while a clip is open: a copy of the document posed by the clip at the playhead, so the edited scene itself never takes animated values.
func (e *Editor) refreshClipPreview() {
	e.closeClipPlayer()
	e.clipScene, e.clipErr = nil, nil
	if e.clip == nil || e.playing || e.Doc == nil {
		e.stopClipLoop()
		return
	}
	if e.BuildErr != nil {
		e.clipErr = e.BuildErr
		e.stopClipLoop()
		return
	}
	if e.CutsceneOpen() && e.cutscene.fcurveAnimPath != "" && e.clipMeta.target != "" {
		if obj, _, _ := e.FindObject(e.clipMeta.target); obj == nil {
			e.stopClipLoop()
			return
		}
	}
	built, player, err := e.buildClipPreview()
	if err != nil {
		e.clipErr = err
		e.stopClipLoop()
		return
	}
	e.clipTime = clampDuration(e.clipTime, player.Length())
	player.Seek(e.clipTime)
	if e.clipPlaying {
		player.Play()
	}
	e.clipScene, e.clipPlayer = built, player
}

// closeClipPlayer releases the preview player's loaded sounds and nested clips and forgets it.
func (e *Editor) closeClipPlayer() {
	if e.clipPlayer != nil {
		e.clipPlayer.Close()
		e.clipPlayer = nil
	}
}

func (e *Editor) buildClipPreview() (*sceneformat.BuiltScene, *animclip.Player, error) {
	data, err := sceneformat.Encode(e.Doc)
	if err != nil {
		return nil, nil, err
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		return nil, nil, err
	}
	built, err := sceneformat.Build(doc, e.Resolver)
	if err != nil {
		return nil, nil, err
	}
	// The preview is drawn through the same pannable 2D view as the edit scene, so it draws every tile too.
	built.DrawAllTiles = true
	player, err := animclip.NewPlayer(cloneClip(e.clip), e.components, animclip.BindScene(built, e.clipMeta.target))
	if err != nil {
		return nil, nil, err
	}
	if mixer := e.ensureClipMixer(); mixer != nil {
		player.WithMixer(mixer)
	}
	if root := e.agentProjectRoot(); root != "" {
		fsys := os.DirFS(root)
		player.WithSoundFS(fsys)
		player.WithClips(animclip.FSClips{FS: fsys})
	}
	if e.clipMeta.path != "" {
		player.WithClipPath(e.clipMeta.path)
	}
	player.OnEventArgs = func(name string, args map[string]any) {
		if len(args) > 0 {
			e.Status = "Clip event: " + name + " (" + formatEventArgs(args) + ")"
			return
		}
		e.Status = "Clip event: " + name
	}
	player.OnSound = func(path string) {
		e.Status = "Clip sound: " + path
		if e.OnClipSound != nil {
			e.OnClipSound(path)
		}
	}
	return built, player, nil
}

func (e *Editor) ensureClipMixer() *sound.Mixer {
	if e == nil || e.scope == nil {
		return nil
	}
	if e.clipMixer == nil || e.clipMixerScope != e.scope {
		var m *sound.Mixer
		e.scope.Run(func() {
			m = sound.NewMixer(e.scope, "editor.clipPreview")
		})
		e.clipMixer = m
		e.clipMixerScope = e.scope
	}
	return e.clipMixer
}

func (e *Editor) cleanupClipAudioScope(cx *core.Scope) {
	if e == nil {
		return
	}
	if e.clipMixerScope == cx {
		e.clipMixer = nil
		e.clipMixerScope = nil
	}
}

func formatEventArgs(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(args))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%v", k, args[k])
	}
	return strings.Join(parts, ", ")
}

func (e *Editor) clipTargetID(target string) (string, error) {
	if target == "" {
		target = e.SelectedID
	}
	if target == "" {
		return "", errors.New("editor: a clip plays on an object; select one or name it")
	}
	if obj, _, _ := e.FindObject(target); obj == nil {
		return "", fmt.Errorf("editor: object %q not found", target)
	}
	return target, nil
}

// clipSeconds converts a playhead time to the seconds a key stores, refusing one outside the open clip.
func (e *Editor) clipSeconds(at time.Duration) (float32, error) {
	if e.clip == nil {
		return 0, ErrNoClip
	}
	if at < 0 || at > animclip.Seconds(e.clip.Length) {
		return 0, fmt.Errorf("editor: time %v is outside the clip's 0 to %vs", at, e.clip.Length)
	}
	return float32(at.Seconds()), nil
}

// keyNumber stores v as a key of p: as float32, stepped inward when rounding to float32 crosses an end of p's range.
func keyNumber(p animclip.Property, v float64) float32 {
	f := float32(v)
	if p.Min != nil && animclip.KeyValue(f) < *p.Min {
		f = math.Nextafter32(f, float32(math.Inf(1)))
	}
	if p.Max != nil && animclip.KeyValue(f) > *p.Max {
		f = math.Nextafter32(f, float32(math.Inf(-1)))
	}
	return f
}

func trackKeyLen(tr resource.Track) int {
	if tr.IsFrameTrack() {
		return len(tr.Frames)
	}
	if tr.IsColorTrack() {
		return len(tr.Colors)
	}
	return len(tr.Keys)
}

func trackKeyTime(tr resource.Track, key int) float32 {
	if tr.IsFrameTrack() {
		return tr.Frames[key].Time
	}
	if tr.IsColorTrack() {
		return tr.Colors[key].Time
	}
	return tr.Keys[key].Time
}

// insertKey inserts k into tr's keys in time order and returns its index.
func insertKey(tr *resource.Track, k resource.Key) int {
	i, _ := slices.BinarySearchFunc(tr.Keys, k.Time, func(a resource.Key, t float32) int {
		switch {
		case a.Time < t:
			return -1
		case a.Time > t:
			return 1
		}
		return 0
	})
	tr.Keys = slices.Insert(tr.Keys, i, k)
	return i
}

// insertFrameKey inserts k into tr's frame keys in time order and returns its index.
func insertFrameKey(tr *resource.Track, k resource.FrameKey) int {
	i, _ := slices.BinarySearchFunc(tr.Frames, k.Time, func(a resource.FrameKey, t float32) int {
		switch {
		case a.Time < t:
			return -1
		case a.Time > t:
			return 1
		}
		return 0
	})
	tr.Frames = slices.Insert(tr.Frames, i, k)
	return i
}

// insertColorKey inserts k into tr's color keys in time order and returns its index.
func insertColorKey(tr *resource.Track, k resource.ColorKey) int {
	i, _ := slices.BinarySearchFunc(tr.Colors, k.Time, func(a resource.ColorKey, t float32) int {
		switch {
		case a.Time < t:
			return -1
		case a.Time > t:
			return 1
		}
		return 0
	})
	tr.Colors = slices.Insert(tr.Colors, i, k)
	return i
}

func clampDuration(d, length time.Duration) time.Duration {
	return min(max(d, 0), length)
}

// editKey runs fn on the track and key named by track and key in a copy of the open clip and records the change as editClip does.
func (e *Editor) editKey(label string, track, key int, fn func(c *resource.Animation, tr *resource.Track) error) error {
	return e.editClip(label, func(c *resource.Animation) error {
		if track < 0 || track >= len(c.Tracks) {
			return fmt.Errorf("editor: clip has no track %d", track)
		}
		tr := &c.Tracks[track]
		if key < 0 || key >= trackKeyLen(*tr) {
			return fmt.Errorf("editor: track %q has no key %d", tr.Property, key)
		}
		return fn(c, tr)
	})
}

// editClip runs fn on a copy of the open clip, checks the result against the component registry and records it as an undoable command; a change that leaves the clip as it was records nothing.
func (e *Editor) editClip(label string, fn func(c *resource.Animation) error) error {
	if e.playing {
		return ErrPlaying
	}
	if e.clip == nil {
		return ErrNoClip
	}
	e.CancelFCurveDrag()
	next := cloneClip(e.clip)
	if err := fn(next); err != nil {
		return err
	}
	if err := e.checkClip(next, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(next, e.clip) {
		return nil
	}
	e.History.Execute(&clipCmd{ed: e, label: label, before: cloneClip(e.clip), after: next})
	return nil
}

type cutsceneFCurveBinding struct {
	viewMode AnimationViewMode
	trackIdx int
	clipIdx  int
	animPath string
}

func (e *Editor) currentCutsceneFCurveBinding() cutsceneFCurveBinding {
	return cutsceneFCurveBinding{
		viewMode: e.cutscene.viewMode,
		trackIdx: e.cutscene.fcurveTrackIdx,
		clipIdx:  e.cutscene.fcurveClipIdx,
		animPath: e.cutscene.fcurveAnimPath,
	}
}

func emptyCutsceneFCurveBinding() cutsceneFCurveBinding {
	return cutsceneFCurveBinding{
		viewMode: AnimationViewDopeSheet,
		trackIdx: -1,
		clipIdx:  -1,
		animPath: "",
	}
}

// swapClipWithSaved records replacing the open clip, its file, target, saved encoding, and disk snapshot as one undoable command.
func (e *Editor) swapClipWithSaved(label string, clip *resource.Animation, meta clipMeta, saved []byte, diskSnap diskSnapshot) {
	e.swapClipWithSavedAndCutsceneBinding(label, clip, meta, saved, diskSnap, emptyCutsceneFCurveBinding())
}

func (e *Editor) swapClipWithSavedAndCutsceneBinding(label string, clip *resource.Animation, meta clipMeta, saved []byte, diskSnap diskSnapshot, nextBind cutsceneFCurveBinding) {
	e.CancelFCurveDrag()
	before, after := e.clipMeta, meta
	beforeSaved := append([]byte(nil), e.clipSaved...)
	afterSaved := append([]byte(nil), saved...)
	beforeDisk := e.disk.clipDisk
	afterDisk := diskSnap
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	beforeHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)
	beforeBind := e.currentCutsceneFCurveBinding()
	e.History.Execute(&clipCmd{
		ed:              e,
		label:           label,
		before:          cloneClip(e.clip),
		after:           cloneClip(clip),
		beforeMeta:      &before,
		afterMeta:       &after,
		hasSaved:        true,
		beforeSaved:     beforeSaved,
		afterSaved:      afterSaved,
		beforeDisk:      beforeDisk,
		afterDisk:       afterDisk,
		hasModes:        true,
		beforeModes:     beforeModes,
		afterModes:      nil,
		hasHidden:       true,
		beforeHidden:    beforeHidden,
		afterHidden:     nil,
		hasCutsceneBind: true,
		beforeCutBind:   beforeBind,
		afterCutBind:    nextBind,
	})
}

// clipCmd replaces the open clip's contents, and for a command that opens, closes or retargets a clip also its file and target. Opening and closing a clip, done or undone, stops its playback and puts the playhead back at the start; retargeting keeps both.
type clipCmd struct {
	ed                    *Editor
	label                 string
	before, after         *resource.Animation
	beforeMeta, afterMeta *clipMeta
	retarget              bool
	hasSaved              bool
	beforeSaved           []byte
	afterSaved            []byte
	beforeDisk            diskSnapshot
	afterDisk             diskSnapshot
	hasModes              bool
	beforeModes           map[fcurveTrackKey]FCurveHandleMode
	afterModes            map[fcurveTrackKey]FCurveHandleMode
	hasHidden             bool
	beforeHidden          map[string]bool
	afterHidden           map[string]bool
	hasSel                bool
	beforeSel             []FCurveKeyRef
	afterSel              []FCurveKeyRef
	beforeSelKey          clipKeyRef
	afterSelKey           clipKeyRef
	hasCutsceneBind       bool
	beforeCutBind         cutsceneFCurveBinding
	afterCutBind          cutsceneFCurveBinding
}

func (c *clipCmd) Label() string { return c.label }

func (c *clipCmd) Do() {
	c.apply(c.after, c.afterMeta, c.afterSaved, c.afterDisk, c.afterModes, c.afterHidden, c.afterSel, c.afterSelKey, c.afterCutBind)
}

func (c *clipCmd) Undo() {
	c.apply(c.before, c.beforeMeta, c.beforeSaved, c.beforeDisk, c.beforeModes, c.beforeHidden, c.beforeSel, c.beforeSelKey, c.beforeCutBind)
}

func (c *clipCmd) apply(clip *resource.Animation, meta *clipMeta, saved []byte, diskSnap diskSnapshot, modes map[fcurveTrackKey]FCurveHandleMode, hidden map[string]bool, sel []FCurveKeyRef, selKey clipKeyRef, bind cutsceneFCurveBinding) {
	e := c.ed
	e.clip = cloneClip(clip)
	if c.hasModes {
		e.fcurve.modes = cloneFCurveModes(modes)
	}
	if c.hasHidden {
		e.fcurve.hiddenTracks = cloneStringBoolMap(hidden)
	}
	if c.hasCutsceneBind {
		e.cutscene.viewMode = bind.viewMode
		e.cutscene.fcurveTrackIdx = bind.trackIdx
		e.cutscene.fcurveClipIdx = bind.clipIdx
		e.cutscene.fcurveAnimPath = bind.animPath
		e.cutscene.structRev++
	}
	if meta != nil {
		if !c.retarget {
			e.stopClipLoop()
			e.clipTime = 0
			e.clipLoading = false
			e.selKey = clipKeyRef{-1, -1}
			e.fcurve.selKeys = nil
			e.fcurve.viewportInit = false
			if !c.hasHidden {
				e.fcurve.hiddenTracks = nil
			}
		}
		e.clipMeta = *meta
	}
	if c.hasSel {
		e.fcurve.selKeys = normalizeFCurveKeyRefs(e.clip, sel)
		e.selKey = selKey
		if e.selKey.track >= 0 && !e.validNumericKey(e.selKey.track, e.selKey.key) {
			if len(e.fcurve.selKeys) > 0 {
				e.selKey = clipKeyRef{track: e.fcurve.selKeys[0].Track, key: e.fcurve.selKeys[0].Key}
			} else {
				e.selKey = clipKeyRef{-1, -1}
			}
		}
	}
	if c.hasSaved {
		if len(saved) > 0 {
			e.clipSaved = append([]byte(nil), saved...)
		} else {
			e.clipSaved = nil
		}
		if diskSnap.exists {
			e.recordClipDiskSnapshot(diskSnap.path, diskSnap.raw)
		} else {
			e.clearClipDiskSnapshot()
		}
	}
	if e.CutsceneOpen() && (e.cutscene.fcurveAnimPath != "" || (c.hasCutsceneBind && (c.beforeCutBind.animPath != "" || c.afterCutBind.animPath != ""))) {
		e.refreshCutscenePreview()
	}
	e.Status = c.label
}

func cloneClip(c *resource.Animation) *resource.Animation {
	if c == nil {
		return nil
	}
	out := *c
	out.Tracks = make([]resource.Track, len(c.Tracks))
	for i, tr := range c.Tracks {
		out.Tracks[i] = tr
		if tr.Keys != nil {
			out.Tracks[i].Keys = make([]resource.Key, len(tr.Keys))
			for j, k := range tr.Keys {
				if k.In != nil {
					v := *k.In
					k.In = &v
				}
				if k.Out != nil {
					v := *k.Out
					k.Out = &v
				}
				out.Tracks[i].Keys[j] = k
			}
		}
		out.Tracks[i].Frames = slices.Clone(tr.Frames)
		out.Tracks[i].Colors = slices.Clone(tr.Colors)
	}
	if c.Tracks == nil {
		out.Tracks = nil
	}
	if c.Events != nil {
		out.Events = make([]resource.Event, len(c.Events))
		for i, ev := range c.Events {
			if ev.Args != nil {
				ev.Args = maps.Clone(ev.Args)
			}
			out.Events[i] = ev
		}
	}
	out.Sounds = slices.Clone(c.Sounds)
	out.Clips = slices.Clone(c.Clips)
	return &out
}
