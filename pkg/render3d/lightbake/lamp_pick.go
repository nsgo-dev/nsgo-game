package lightbake

// pickedLights is how many lamps, point and spot lights without a radius, a scene has at least for a path to take one of them, rather than all, where it goes on from a rough surface. What such a vertex gives a pixel is averaged with many others, so one shadow ray for the lamp that likely matters most tells about as much as a ray for each. With fewer lamps the rays it saves are too few to be worth it.
const pickedLights = 6

// pickedFloor is the share of the picks that goes to all lamps in reach alike. What a lamp would give a vertex says nothing about a wall between them, so a lamp that looks weak beside a hidden strong one must still come up often.
const pickedFloor = 0.1

// sharpPdf is the density above which a sampled direction is so close to a mirror's that the light it brings back is seen, rather than averaged.
const sharpPdf = 100

// isLamp reports whether l is one of the lights a path may pick from: those no sampled ray can hit, but for the sun and its like.
func (l *StaticLight) isLamp() bool {
	return (l.Kind == LightPoint || l.Kind == LightSpot) && !l.isSphere()
}

// picksLamps reports whether the scene has lamps enough to pick from.
func (rt *rayTracer) picksLamps() bool {
	n := 0
	for i := range rt.lights {
		if l := &rt.lights[i]; l.isLamp() && l.Intensity > 0 {
			n++
		}
	}
	return n >= pickedLights
}

// lampPick picks one lamp among those offered to it: each comes up by what it would bring, as if nothing stood before it, with pickedFloor of the picks shared alike. Where no lamp is hidden, the one picked then brings nearly as much as all of them together. CamLamps does the same.
type lampPick struct {
	u                   float32 // what is left of the number that picks
	alike               bool
	lamp                int
	gives, total, count float32
}

// newLampPick returns a pick decided by u in [0, 1).
func newLampPick(u float32) lampPick {
	if u < pickedFloor {
		return lampPick{u: u / pickedFloor, alike: true, lamp: -1}
	}
	return lampPick{u: (u - pickedFloor) / (1 - pickedFloor), lamp: -1}
}

// offer adds lamp i, which would bring gives, above 0.
func (k *lampPick) offer(i int, gives float32) {
	k.total += gives
	k.count++
	p := gives / k.total
	if k.alike {
		p = 1 / k.count
	}
	if k.u < p {
		k.lamp, k.gives = i, gives
		k.u /= p
	} else {
		k.u = (k.u - p) / (1 - p)
	}
}

// pmf returns the probability of the lamp picked.
func (k *lampPick) pmf() float32 {
	return pickedFloor/k.count + (1-pickedFloor)*k.gives/k.total
}
