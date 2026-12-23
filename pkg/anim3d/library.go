package anim3d

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// ErrLibrary is wrapped by every error a Library returns for a clip it cannot hold.
var ErrLibrary = errors.New("anim3d: clip library")

// Library is a set of clips by name, gathered from any number of glTF files such as animation-only clip packs, so a StateMachine, a Graph (BuildGraphWithLibrary) or a caller sampling clips can play clips their model's file does not contain.
//
// A clip's joint indices belong to the rig it was authored on, so a library collects clips of one skeleton; Retarget converts the whole library for another skeleton. The zero value is an empty library ready to use.
type Library struct {
	clips map[string]*Clip
	names []string
}

// Add adds clip under its name. An unnamed clip and a name the library already holds are errors wrapping ErrLibrary.
func (l *Library) Add(clip *Clip) error {
	if clip == nil {
		return fmt.Errorf("%w: nil clip", ErrLibrary)
	}
	if clip.Name == "" {
		return fmt.Errorf("%w: a clip needs a name", ErrLibrary)
	}
	if _, ok := l.clips[clip.Name]; ok {
		return fmt.Errorf("%w: clip %q is already in the library", ErrLibrary, clip.Name)
	}
	if l.clips == nil {
		l.clips = make(map[string]*Clip)
	}
	l.clips[clip.Name] = clip
	l.names = append(l.names, clip.Name)
	return nil
}

// AddGLTF adds every named animation of doc as a clip (see ClipFromGLTF), in document order, and skips unnamed ones. It adds nothing when an animation fails to convert or a name is already in the library or repeats in doc.
func (l *Library) AddGLTF(doc *gltf.Document) error {
	clips, err := ClipsFromGLTF(doc)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(clips))
	for _, c := range clips {
		if c.Name == "" {
			continue
		}
		if _, ok := l.clips[c.Name]; ok || seen[c.Name] {
			return fmt.Errorf("%w: clip %q is already in the library", ErrLibrary, c.Name)
		}
		seen[c.Name] = true
	}
	for _, c := range clips {
		if c.Name != "" {
			_ = l.Add(c)
		}
	}
	return nil
}

// Clip returns the clip named name.
func (l *Library) Clip(name string) (*Clip, bool) {
	if l == nil {
		return nil, false
	}
	c, ok := l.clips[name]
	return c, ok
}

// Names returns the clip names in the order they were added.
func (l *Library) Names() []string {
	if l == nil {
		return nil
	}
	return slices.Clone(l.names)
}

// Retarget returns a new library holding every clip retargeted from srcRig onto dstRig through the two bone maps (see the Retarget function), under the same names and in the same order.
func (l *Library) Retarget(srcRig, dstRig *Rig, srcMap, dstMap *BoneMap, opts RetargetOptions) (*Library, error) {
	out := &Library{}
	for _, name := range l.names {
		c, err := Retarget(l.clips[name], srcRig, dstRig, srcMap, dstMap, opts)
		if err != nil {
			return nil, fmt.Errorf("clip %q: %w", name, err)
		}
		_ = out.Add(c)
	}
	return out, nil
}

// Pair returns the paired animation that the clip named name plays a side of, with the partner its pairing metadata names (see NewClipPair). name may be either clip of the pair. A missing clip, a clip without pairing metadata or a partner the library lacks is an error wrapping ErrClipPair.
func (l *Library) Pair(name string) (ClipPair, error) {
	c, ok := l.Clip(name)
	if !ok {
		return ClipPair{}, fmt.Errorf("%w: no clip %q in the library", ErrClipPair, name)
	}
	if c.Pair == nil {
		return ClipPair{}, fmt.Errorf("%w: clip %q has no pairing metadata", ErrClipPair, name)
	}
	partner, ok := l.Clip(c.Pair.Partner)
	if !ok {
		return ClipPair{}, fmt.Errorf("%w: clip %q names partner %q, which is not in the library", ErrClipPair, name, c.Pair.Partner)
	}
	if c.Pair.Role == PairRoleB {
		return NewClipPair(partner, c)
	}
	return NewClipPair(c, partner)
}
