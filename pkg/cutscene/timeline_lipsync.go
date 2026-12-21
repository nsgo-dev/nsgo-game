package cutscene

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

type lipSyncClipRuntime struct {
	trackIdx int
	clipIdx  int
	target   string
	source   string
	start    time.Duration
	end      time.Duration
	track    sound.VisemeTrack
	hasTrack bool
}

func (p *TimelinePlayer) initLipSync() error {
	targetSet := make(map[string]struct{})
	visemeCache := make(map[string]sound.VisemeTrack)
	visemeLoaded := make(map[string]bool)

	resolveTrack := func(source string, cPath string) (sound.VisemeTrack, bool, error) {
		if vt, ok := p.target.VisemeTracks[source]; ok && len(vt.Frames) > 0 {
			return vt, true, nil
		}
		if visemeLoaded[source] {
			vt := visemeCache[source]
			return vt, len(vt.Frames) > 0, nil
		}
		visemeLoaded[source] = true
		if p.target.LoadVisemes != nil {
			vt, err := p.target.LoadVisemes(source)
			if err != nil {
				return sound.VisemeTrack{}, false, timelineFieldErrorWrap(cPath, fmt.Sprintf("cutscene: load visemes %q: %v", source, err), err)
			}
			visemeCache[source] = vt
			return vt, len(vt.Frames) > 0, nil
		}
		if p.target.FS != nil {
			if clean, err := validateRelativeAssetPath(source); err == nil {
				if data, err := fs.ReadFile(p.target.FS, clean); err == nil && len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
					if vt, err := sound.AnalyzeWAVVisemes(data, 60); err == nil && len(vt.Frames) > 0 {
						visemeCache[source] = vt
						return vt, true, nil
					}
				}
			}
		}
		return sound.VisemeTrack{}, false, nil
	}

	hasDefaultBinder := p.target.LipSync != nil && p.target.LipSync[""] != nil
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		if tr.Kind != TrackSound {
			continue
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			targetID := cl.Target
			if targetID == "" {
				targetID = tr.Target
			}
			if targetID == "" && !hasDefaultBinder {
				continue
			}
			cPath := loaderr.Path("tracks", ti, "clips", ci, "source")
			vt, hasTrack, err := resolveTrack(cl.Source, cPath)
			if err != nil {
				return err
			}
			start := time.Duration(cl.Start)
			dur := time.Duration(cl.Duration)
			if dur <= 0 && hasTrack && vt.Duration > 0 {
				dur = vt.Duration
			}
			p.lipSyncClips = append(p.lipSyncClips, lipSyncClipRuntime{
				trackIdx: ti,
				clipIdx:  ci,
				target:   targetID,
				source:   cl.Source,
				start:    start,
				end:      start + dur,
				track:    vt,
				hasTrack: hasTrack,
			})
			targetSet[targetID] = struct{}{}
		}
	}

	if len(targetSet) == 0 {
		return nil
	}

	p.lipSyncOrder = slices.Sorted(maps.Keys(targetSet))
	p.lipSyncBinders = make(map[string]*scenemodel.LipSyncBinder, len(p.lipSyncOrder))
	p.lipSyncLast = make(map[string]sound.VisemeWeights, len(p.lipSyncOrder))
	sil := sound.SilenceVisemeWeights()

	for _, id := range p.lipSyncOrder {
		p.lipSyncLast[id] = sil
		if b := p.target.LipSync[id]; b != nil {
			p.lipSyncBinders[id] = b
			if p.mode3D && id != "" {
				p.trackObject3D(id)
				for _, d := range p.morphDrawablesFor(id) {
					p.bindMorphDrawable(d)
				}
			}
			continue
		}
		if p.mode3D && id != "" {
			p.trackObject3D(id)
			drawables := p.morphDrawablesFor(id)
			if len(drawables) > 0 {
				for _, d := range drawables {
					p.bindMorphDrawable(d)
				}
				if b := scenemodel.NewLipSyncBinderDrawables(drawables, p.target.LipSyncOptions); b.HasBindings() {
					p.lipSyncBinders[id] = b
				}
			}
		}
	}
	return nil
}

func (p *TimelinePlayer) resetLipSync() {
	p.finishLipSync(true)
}

// finishLipSync resets all lip-sync binders to baseline silence before invoking any OnVisemes callbacks (gated on notify).
func (p *TimelinePlayer) finishLipSync(notify bool) {
	if len(p.lipSyncOrder) == 0 {
		return
	}
	sil := sound.SilenceVisemeWeights()
	var changed []string
	for _, id := range p.lipSyncOrder {
		if b := p.lipSyncBinders[id]; b != nil {
			b.Reset()
		}
		if prev, ok := p.lipSyncLast[id]; !ok || prev != sil {
			p.lipSyncLast[id] = sil
			if notify && p.target.OnVisemes != nil {
				changed = append(changed, id)
			}
		}
	}
	if len(changed) == 0 {
		return
	}
	gen := p.gen
	poseGen := p.poseGen
	for _, id := range changed {
		p.target.OnVisemes(id, sil)
		if p.gen != gen || p.poseGen != poseGen {
			return
		}
	}
}

func (p *TimelinePlayer) evalLipSync(at, dt time.Duration, fromSeek, notify bool) {
	if len(p.lipSyncOrder) == 0 {
		return
	}
	gen := p.gen
	poseGen := p.poseGen
	sil := sound.SilenceVisemeWeights()

	liveSampled := false
	for _, id := range p.lipSyncOrder {
		w := sil
		var matched *lipSyncClipRuntime
		for i := range p.lipSyncClips {
			cl := &p.lipSyncClips[i]
			if cl.target != id {
				continue
			}
			active := at >= cl.start && (at < cl.end || (at == p.length && cl.end == p.length && cl.end > cl.start))
			if active {
				matched = cl
			}
		}
		if matched != nil {
			if matched.hasTrack {
				w = matched.track.Sample(at - matched.start)
			} else if !fromSeek && p.target.VoiceAnalyzer != nil {
				if !liveSampled {
					p.target.VoiceAnalyzer.SnapshotInto(&p.lipSyncSnap)
					liveSampled = true
				}
				w = p.lipSyncSnap.Visemes
			}
		}

		if b := p.lipSyncBinders[id]; b != nil {
			if fromSeek || dt <= 0 {
				b.ApplyImmediate(w)
			} else {
				b.Apply(w, dt)
			}
		}
		if notify && p.target.OnVisemes != nil {
			if prev, ok := p.lipSyncLast[id]; !ok || prev != w {
				p.lipSyncLast[id] = w
				p.target.OnVisemes(id, w)
				if p.gen != gen || p.poseGen != poseGen {
					return
				}
			}
		} else {
			p.lipSyncLast[id] = w
		}
	}
}
