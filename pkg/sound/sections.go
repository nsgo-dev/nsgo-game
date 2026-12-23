package sound

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
)

const (
	// sectionProgressInterval is how often PlaySections polls an intro player's position to schedule its handoff ahead of OnEnd. NSGo clamps ProgressInterval to at least 16 ms.
	sectionProgressInterval = 16 * time.Millisecond
	// sectionHandoffLead starts a preloaded two-file loop slightly ahead of the intro's known end so playback does not wait a full engine turn after OnEnd.
	sectionHandoffLead = 20 * time.Millisecond
)

// SectionedTrack pairs an intro section played once with a loop section that repeats indefinitely after the intro ends.
//
// Prefer Music.PlayLooped with a single audio file and a loop point when you control the asset: two-file playback coordinates two audio.Players across an engine turn and may still leave a slight seam depending on the backend and load.
type SectionedTrack struct {
	Intro audio.Source
	Loop  audio.Source
}

// PlayLooped plays src from the beginning on the first pass and loops back to loopStart each time it reaches its end, fading in over fade as any previous music fades out. It is PlayLoopedRange with no loop end.
//
// Playback always loops regardless of mu.Loop, without changing mu.Loop for subsequent Play calls. A loopStart <= 0 (or >= the track's duration) loops the full track from the start. If src is empty, PlayLooped stops the music over fade. PlayAuthoredLoop takes the loop from a WAV file's smpl chunk instead.
func (mu *Music) PlayLooped(src audio.Source, loopStart, fade time.Duration) {
	mu.PlayLoopedRange(src, loopStart, 0, fade)
}

// PlayLoopedRange plays src from the beginning on the first pass and, each time it reaches loopEnd, returns to loopStart, fading in over fade as any previous music fades out. It opens one audio.Player with audio.PlayerOptions.LoopStart and LoopEnd so the loop runs inside the native player with no two-player handoff seam; a loop end before the file's end skips the silence an AAC or MP3 encoder pads the track with.
//
// Playback always loops regardless of mu.Loop, without changing mu.Loop for subsequent Play calls. A loopStart <= 0 (or >= the track's duration) loops from the start; a loopEnd <= 0, at or before the loop start, or at or past the track's end loops at the track's end, as PlayLooped does. If src is empty, PlayLoopedRange stops the music over fade.
//
// As with Play, when real-time software output is enabled on the mixer, decodable sources (WAV, Ogg Vorbis, or SoftwareOutputOptions.DecodeSource) route live through the group's stateful DSP chain without offline baking, Ogg Vorbis streamed as it plays; otherwise in-memory Ogg Vorbis data is transcoded to WAV for the platform's player and a src holding in-memory 16-bit PCM WAV data is processed through the music's group bus effect chain (SetGroupEffects) before playing.
func (mu *Music) PlayLoopedRange(src audio.Source, loopStart, loopEnd, fade time.Duration) {
	if sourceEmpty(src) {
		mu.Stop(fade)
		return
	}
	mu.playSingle(src, true, max(0, loopStart), max(0, loopEnd), fade)
}

// PlayWithIntro plays track's intro once and hands off to its looping section, fading in over fade as any previous music fades out.
//
// Prefer PlayLooped with a single file and a loop point for a sample-accurate loop seam; PlayWithIntro is for assets split across two files.
func (mu *Music) PlayWithIntro(track SectionedTrack, fade time.Duration) {
	mu.PlaySections(track.Intro, track.Loop, fade)
}

// PlaySections plays intro once without looping, preloads loop with looping enabled, and hands off to loop at the end of intro, fading in over fade as any previous music fades out. When the backend reports intro's duration and progress, loop is scheduled slightly ahead of intro's end rather than waiting for OnEnd, with OnEnd kept as a fallback when duration is unknown; intro finishes its remaining samples before closing. Because this coordinates two audio.Players across the engine turn, it may still leave a slight seam under load or on the web; prefer PlayLooped with a single file and a loop point where possible. Stopping or starting another track before intro ends cancels loop so it never plays.
//
// If intro is empty, loop plays directly with looping enabled; if loop is empty, intro plays once without looping; if both are empty, PlaySections stops the music over fade.
//
// Each source is processed through the music's group bus effect chain (SetGroupEffects) before playing, as Play does.
func (mu *Music) PlaySections(intro, loop audio.Source, fade time.Duration) {
	hasIntro := !sourceEmpty(intro)
	hasLoop := !sourceEmpty(loop)
	if !hasIntro && !hasLoop {
		mu.Stop(fade)
		return
	}
	if !hasIntro {
		mu.playSingle(loop, true, 0, 0, fade)
		return
	}
	if !hasLoop {
		mu.playSingle(intro, false, 0, 0, fade)
		return
	}
	intro = mu.m.platformSource(mu.Group, intro)
	loop = mu.m.platformSource(mu.Group, loop)

	var introTrack, loopTrack *track
	mu.m.cx.Run(func() {
		loopTrack = &track{source: loop}
		endLoop := func() {
			loopTrack.playing, loopTrack.blocked, loopTrack.done = false, false, true
			mu.syncBlocked()
			mu.m.syncBusDucking()
		}
		loopTrack.p = audio.NewPlayer(mu.m.cx, loop, audio.PlayerOptions{
			OnEnd: endLoop,
			OnError: func(err error) {
				mu.handleError(loopTrack, err, false)
			},
		})

		introTrack = &track{next: loopTrack, source: intro}
		introTrack.p = audio.NewPlayer(mu.m.cx, intro, audio.PlayerOptions{
			ProgressInterval: sectionProgressInterval,
			OnLoad: func(dur time.Duration) {
				mu.scheduleHandoff(introTrack, introTrack.p.Position(), dur)
			},
			OnProgress: func(pos, dur time.Duration) {
				mu.scheduleHandoff(introTrack, pos, dur)
			},
			OnBuffer: func(buffering bool) {
				if buffering {
					introTrack.cancelHandoff()
					return
				}
				mu.scheduleHandoff(introTrack, introTrack.p.Position(), introTrack.p.Duration())
			},
			OnEnd: func() {
				introTrack.playing, introTrack.blocked, introTrack.done = false, false, true
				introTrack.cancelHandoff()
				if introTrack.next != nil {
					mu.handoff(introTrack)
				} else {
					mu.finishPrev(introTrack)
					mu.syncBlocked()
					mu.m.syncBusDucking()
				}
			},
			OnError: func(err error) {
				mu.handleError(introTrack, err, true)
			},
		})
	})
	loopTrack.p.SetLoop(true)
	introTrack.p.SetLoop(false)
	mu.fadeTo(introTrack, fade)
}

func (mu *Music) playSingle(src audio.Source, loop bool, loopStart, loopEnd, fade time.Duration) {
	if mu.m.rt != nil {
		pcm, ogg, opener, err := mu.m.softwareMusicSource(src)
		if err == nil {
			loopFrame := 0
			if pcm != nil && loopStart > 0 {
				// Rounding, not truncating, keeps a loop start computed from a frame (WAVLoop's, or frame*time.Second/rate) on that frame despite floating-point error.
				loopFrame = int(math.Round(loopStart.Seconds() * float64(pcm.sampleRate)))
				if loopFrame < 0 || loopFrame >= pcm.frames {
					loopFrame = 0
				}
			}
			if ogg != nil && loopStart > 0 {
				// A streamed track's length is unknown until it plays through; a loop point past its end loops the whole track.
				loopFrame = max(0, int(math.Round(loopStart.Seconds()*float64(ogg.sampleRate))))
			}
			if opener != nil && loopStart > 0 {
				loopFrame = max(0, int(math.Round(loopStart.Seconds()*float64(opener.sampleRate))))
				if opener.frames > 0 && int64(loopFrame) >= opener.frames {
					loopFrame = 0
				}
			}
			// A loop end outside (loopFrame, frames) loops at the track's end, as audio.PlayerOptions.LoopEnd does; a streamed track's end is unknown, so a loop end past it is simply never reached.
			endFrame := 0
			if loopEnd > 0 {
				rate, frames := 0, math.MaxInt
				switch {
				case pcm != nil:
					rate, frames = pcm.sampleRate, pcm.frames
				case ogg != nil:
					rate = ogg.sampleRate
				case opener != nil:
					rate = opener.sampleRate
					if opener.frames > 0 {
						frames = int(opener.frames)
					}
				}
				endFrame = int(math.Round(loopEnd.Seconds() * float64(rate)))
				if endFrame <= loopFrame || endFrame >= frames {
					endFrame = 0
				}
			}
			t := &track{
				source:         src,
				rtPCM:          pcm,
				rtOgg:          ogg,
				rtStreamOpener: opener,
				rtLoop:         loop,
				rtLoopStart:    loopFrame,
				rtLoopEnd:      endFrame,
			}
			t.onStreamError = func(err error) {
				t.close()
				mu.handleError(t, err, false)
			}
			mu.fadeTo(t, fade)
			return
		}
		if !errors.Is(err, audio.NotSupported) {
			t := &track{source: src}
			mu.fadeTo(t, fade)
			mu.handleError(t, err, false)
			return
		}
	}
	src = mu.m.platformSource(mu.Group, src)
	var t *track
	mu.m.cx.Run(func() {
		t = &track{source: src}
		end := func() {
			t.playing, t.blocked, t.done = false, false, true
			mu.syncBlocked()
			mu.m.syncBusDucking()
		}
		t.p = audio.NewPlayer(mu.m.cx, src, audio.PlayerOptions{
			LoopStart: max(0, loopStart),
			LoopEnd:   max(0, loopEnd),
			OnEnd:     end,
			OnError: func(err error) {
				mu.handleError(t, err, false)
			},
		})
	})
	t.p.SetLoop(loop)
	mu.fadeTo(t, fade)
}

// PlayStream plays an open AudioStream (such as WAVStream, FLACStream, OpusStream, OggStream, or MultiStemStream) through the mixer's real-time software output in bounded memory, crossfading over fade. Music takes ownership of st and closes it when playback ends or is replaced. Returns an error when real-time software output is not enabled or st is nil.
func (mu *Music) PlayStream(st AudioStream, fade time.Duration) error {
	return mu.PlayStreamLooped(st, mu.Loop, 0, 0, fade)
}

// PlayStreamLooped plays an open AudioStream with optional sample-accurate LoopStart/LoopEnd (in source frames) through the mixer's real-time software output in bounded memory, crossfading over fade. Music takes ownership of st and closes it when playback ends or is replaced.
func (mu *Music) PlayStreamLooped(st AudioStream, loop bool, loopStart, loopEnd int64, fade time.Duration) error {
	if mu == nil || mu.m == nil || mu.m.rt == nil {
		return errors.New("sound: PlayStream requires real-time software output (Mixer.EnableSoftwareOutput)")
	}
	if st == nil {
		mu.Stop(fade)
		return nil
	}
	ms, _ := st.(*MultiStemStream)
	t := &track{
		rtStream:    st,
		rtMultiStem: ms,
		rtLoop:      loop,
		rtLoopStart: int(max(loopStart, 0)),
		rtLoopEnd:   int(max(loopEnd, 0)),
	}
	t.onStreamError = func(err error) {
		t.close()
		mu.handleError(t, err, false)
	}
	mu.fadeTo(t, fade)
	return nil
}

// PlayStems plays multiple AudioStreams in strict sample-locked synchrony through the mixer's real-time software output in bounded memory, crossfading over fade. Individual stem volumes can be adjusted live with Music.SetStemVolume.
func (mu *Music) PlayStems(stems []AudioStream, opts MultiStemOptions, fade time.Duration) error {
	if mu == nil || mu.m == nil || mu.m.rt == nil {
		return errors.New("sound: PlayStems requires real-time software output (Mixer.EnableSoftwareOutput)")
	}
	if len(stems) == 0 {
		mu.Stop(fade)
		return nil
	}
	if opts.OutputSampleRate <= 0 {
		opts.OutputSampleRate = mu.m.rt.sampleRate
	}
	if opts.OutputChannels <= 0 {
		opts.OutputChannels = mu.m.rt.channels
	}
	ms, err := NewMultiStemStream(stems, opts)
	if err != nil {
		return err
	}
	return mu.PlayStreamLooped(ms, opts.Loop, opts.LoopStart, opts.LoopEnd, fade)
}

// SetStemVolume adjusts stem index's linear gain in [0, 1] on the active multi-stem track, if any.
func (mu *Music) SetStemVolume(index int, volume float32) {
	if mu == nil || mu.current == nil || mu.current.rtMultiStem == nil {
		return
	}
	mu.current.rtMultiStem.SetStemVolume(index, volume)
}

// StemVolume returns stem index's linear gain in [0, 1] on the active multi-stem track, or 0 if none is active.
func (mu *Music) StemVolume(index int) float32 {
	if mu == nil || mu.current == nil || mu.current.rtMultiStem == nil {
		return 0
	}
	return mu.current.rtMultiStem.StemVolume(index)
}

// scheduleHandoff arms (or tightens) a timer to start intro's armed loop slightly ahead of intro's known end.
func (mu *Music) scheduleHandoff(intro *track, pos, dur time.Duration) {
	if dur <= 0 || intro.done || !intro.playing || mu.current != intro || intro.next == nil {
		return
	}
	lead := min(sectionHandoffLead, dur/2)
	delay := dur - pos - lead
	if delay <= 0 {
		intro.cancelHandoff()
		mu.handoff(intro)
		return
	}
	intro.cancelHandoff()
	mu.m.cx.Run(func() {
		intro.stopHandoff = mu.m.cx.AfterFunc(delay, func() {
			intro.stopHandoff = nil
			if !intro.playing || intro.done {
				return
			}
			mu.handoff(intro)
		})
	})
}

// handoff replaces intro with its armed loop track if intro is still current, or closes the loop track if intro was stopped or superseded.
func (mu *Music) handoff(intro *track) {
	intro.cancelHandoff()
	next := intro.next
	intro.next = nil
	if next == nil {
		return
	}
	if mu.current != intro {
		next.close()
		next.done = true
		return
	}
	next.level = intro.level
	mu.current = next
	mu.syncBlocked()
	if intro.done {
		intro.close()
	} else {
		// Early handoff: keep intro alive for its remaining samples so OnEnd closes it cleanly, while linking it to next so volume, pause and Stop affect both.
		next.prev = intro
	}
	mu.apply()
}

// finishPrev closes an intro track that already handed off early and detaches it from whichever track still references it.
func (mu *Music) finishPrev(intro *track) {
	detached := false
	if mu.current != nil && mu.current.prev == intro {
		mu.current.prev = nil
		detached = true
	}
	for _, o := range mu.out {
		if o.prev == intro {
			o.prev = nil
			detached = true
		}
	}
	if detached || slices.Contains(mu.out, intro) {
		intro.close()
	}
}

// cancelHandoff stops any armed pre-end handoff timer on t.
func (t *track) cancelHandoff() {
	if t.stopHandoff != nil {
		t.stopHandoff()
		t.stopHandoff = nil
	}
}

// cancelNext closes and detaches an armed continuation track so it never starts.
func (t *track) cancelNext() {
	t.cancelHandoff()
	if t.next == nil {
		return
	}
	t.next.close()
	t.next.done = true
	t.next = nil
}

func sourceEmpty(src audio.Source) bool {
	return src.URI == "" && len(src.Data) == 0
}
