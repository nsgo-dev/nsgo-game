package sound

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
)

// loopBoundarySlack is how far a beat may lie from a loop region's ends and still count as on them: a region authored in sample frames, or in rounded seconds, does not fall on the beat exactly.
const loopBoundarySlack = time.Millisecond

// loopRegion is the part of a clip its loop repeats, as audio.Voice's LoopStart and LoopEnd give it: end 0 is the clip's end, and the zero loopRegion repeats the whole clip.
type loopRegion struct{ start, end time.Duration }

func (r loopRegion) isZero() bool { return r == loopRegion{} }

// bounds returns the region's start and end in a clip lasting dur, 0 when it is not known, falling back as audio.Voice does: to the clip's start for a start past its end, and to its end for an end past it. Both are 0 while the end is not known.
func (r loopRegion) bounds(dur time.Duration) (start, end time.Duration) {
	start, end = r.start, r.end
	if dur > 0 && start >= dur {
		start = 0
	}
	if end <= start || dur > 0 && end > dur {
		end = dur
	}
	if end <= start {
		return 0, 0
	}
	return start, end
}

// wrapLoop returns the position in a clip repeating start to end after playing for pos from its beginning.
func wrapLoop(pos, start, end time.Duration) time.Duration {
	if end <= start || pos < end {
		return pos
	}
	return start + (pos-start)%(end-start)
}

// clipRegion returns the region c repeats when it loops: its own, or else the one authored into its first source.
func (im *InteractiveMusic) clipRegion(c *MusicClip) loopRegion {
	if c == nil || !c.Loop {
		return loopRegion{}
	}
	if c.LoopStart > 0 || c.LoopEnd > 0 {
		return loopRegion{start: loopSeconds(c.LoopStart), end: loopSeconds(c.LoopEnd)}
	}
	if paths := clipPaths(c); len(paths) > 0 {
		if a := im.assets[paths[0]]; a != nil {
			return a.authored
		}
	}
	return loopRegion{}
}

// launchRegion returns the region c repeats when it is launched looping, as loop says, and the zero loopRegion when it plays once.
func (im *InteractiveMusic) launchRegion(c *MusicClip, loop bool) loopRegion {
	if !loop {
		return loopRegion{}
	}
	return im.clipRegion(c)
}

// authoredRegion returns the loop authored into src's WAV file or recorded for it in the asset manifest, or the zero loopRegion.
func authoredRegion(src audio.Source) loopRegion {
	start, end, ok := WAVLoop(src)
	if !ok {
		start, end, _ = recordedLoop(src)
	}
	return loopRegion{start: start, end: end}
}

// loopSeconds converts a loop point in seconds, taking a negative or NaN one as 0.
func loopSeconds(sec float64) time.Duration {
	ns := math.Round(sec * float64(time.Second))
	switch {
	case !(ns > 0):
		return 0
	case ns >= math.MaxInt64:
		return math.MaxInt64
	}
	return time.Duration(ns)
}

// streamFrame returns the frame at t in audio at rate frames a second.
func streamFrame(t time.Duration, rate int) int64 {
	return int64(math.Round(t.Seconds() * float64(rate)))
}

// loopBounds returns where ac's loop starts and ends, both 0 for a clip that plays once or whose end is not known yet.
func (ac *activeClip) loopBounds() (start, end time.Duration) {
	if ac == nil || !ac.loop {
		return 0, 0
	}
	return ac.region.bounds(ac.duration())
}

// clipBeat returns the beats ac has played when its clock is at pos. Each pass of a loop region adds the region's beats, so the count goes on through the loop, also under a BeatTiming whose tempo changes within the clip.
func (im *InteractiveMusic) clipBeat(ac *activeClip, pos time.Duration) float64 {
	if ac == nil || ac.region.isZero() {
		return im.safeBeat(pos)
	}
	start, end := ac.loopBounds()
	if end <= start || pos < end {
		return im.safeBeat(pos)
	}
	laps := (pos - start) / (end - start)
	return im.safeBeat(wrapLoop(pos, start, end)) + float64(laps)*(im.safeBeat(end)-im.safeBeat(start))
}

// clipTime is clipBeat's inverse: where ac's clock is after beat beats.
func (im *InteractiveMusic) clipTime(ac *activeClip, beat float64) time.Duration {
	if ac == nil || ac.region.isZero() {
		return im.timing.Time(beat)
	}
	start, end := ac.loopBounds()
	first, last := im.safeBeat(start), im.safeBeat(end)
	if end <= start || last <= first || beat < last {
		return im.timing.Time(beat)
	}
	laps := math.Floor((beat - first) / (last - first))
	return im.timing.Time(beat-laps*(last-first)) + time.Duration(laps)*(end-start)
}

// nextBoundary returns the first whole beat, or the first bar line for TransitionBar, after beat.
func (im *InteractiveMusic) nextBoundary(beat float64, at TransitionAt) float64 {
	if at != TransitionBar {
		return math.Floor(beat+beatEpsilon) + 1
	}
	_, inBar := im.timing.Bar(beat + beatEpsilon)
	if math.IsNaN(inBar) || math.IsInf(inBar, 0) {
		inBar = 0
	}
	per := im.timing.BeatsPerBar(beat + beatEpsilon)
	if per <= 0 {
		per = defaultInteractiveBeatsPerBar
	}
	return math.Round(beat + beatEpsilon + float64(per) - inBar)
}

// nextLoopBoundary returns the clock position of the next beat or bar line, as at says, of the current clip, which repeats start to end: the clip's own beats, so past end it is the first one from start on.
func (im *InteractiveMusic) nextLoopBoundary(elapsed, start, end time.Duration, at TransitionAt) time.Duration {
	pos := wrapLoop(elapsed, start, end)
	next := im.timing.Time(im.nextBoundary(im.safeBeat(pos), at))
	if next > end+loopBoundarySlack {
		first := time.Duration(0)
		if start > loopBoundarySlack {
			first = im.timing.Time(im.nextBoundary(im.safeBeat(start-loopBoundarySlack), at))
		}
		// A region shorter than a bar may hold no bar line; switch as it wraps then.
		if first >= end {
			first = start
		}
		next = end + max(0, first-start)
	} else {
		next = min(next, end)
	}
	return elapsed - pos + next
}

// loopBar returns beat, wrapped by the whole bars the loop region from start to end holds, or by its whole beats when it is shorter than a bar.
func (im *InteractiveMusic) loopBar(beat float64, start, end time.Duration) float64 {
	first := math.Round(im.safeBeat(start))
	period := math.Round(im.safeBeat(end)) - first
	if per := float64(im.timing.BeatsPerBar(first)); per > 0 && period >= per {
		period -= math.Mod(period, per)
	}
	if period < 1 || beat < first+period {
		return beat
	}
	return first + math.Mod(beat-first, period)
}
