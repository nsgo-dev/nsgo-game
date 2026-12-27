package scenemodel

import (
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// unpackWorkers is how many packed pictures unpackAhead holds decoded at once.
const unpackWorkers = 3

// unpackAhead decodes the packed pictures of a scene in the background, a few ahead of the renderer that uploads them one after another, so a scene loads as fast as with pictures decoded beforehand and never holds more than unpackWorkers of them.
type unpackAhead struct {
	mu    sync.Mutex
	jobs  map[*Texture]*unpackJob
	slots chan struct{} // one for each picture that is being decoded or waits for its upload
	quit  chan struct{}
}

type unpackJob struct {
	done chan struct{} // nil until a worker starts it
	buf  render3d.PixelBuffer
	err  error
}

// packedTextures lists the textures of drawables that unpackAhead can prepare, in the order in which a renderer uploads them.
func packedTextures(drawables []*Drawable) []*Texture {
	var out []*Texture
	seen := map[*Texture]bool{}
	for _, d := range drawables {
		for i := range d.Parts {
			m := &d.Parts[i].Material
			for _, t := range []*Texture{m.BaseColorTexture, m.MetallicRoughnessTexture, m.NormalTexture, m.OcclusionTexture, m.EmissiveTexture} {
				if t == nil || seen[t] || t.Precision != render3d.TexturePrecision8 {
					continue
				}
				seen[t] = true
				if _, ok := t.Image.(*render3d.EncodedImage); ok {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// newUnpackAhead starts to decode textures in their order. It returns nil, which take and stop accept, when there are none.
func newUnpackAhead(textures []*Texture) *unpackAhead {
	if len(textures) == 0 {
		return nil
	}
	u := &unpackAhead{jobs: make(map[*Texture]*unpackJob, len(textures)), slots: make(chan struct{}, unpackWorkers), quit: make(chan struct{})}
	for _, t := range textures {
		u.jobs[t] = &unpackJob{}
	}
	go func() {
		for _, t := range textures {
			select {
			case u.slots <- struct{}{}:
			case <-u.quit:
				return
			}
			u.mu.Lock()
			job := u.jobs[t]
			if job != nil {
				job.done = make(chan struct{})
			}
			u.mu.Unlock()
			if job == nil { // the renderer needed it earlier and decoded it itself
				<-u.slots
				continue
			}
			go func() {
				defer close(job.done)
				job.buf, job.err = render3d.PixelBufferFromImageRGBA8(t.Image)
			}()
		}
	}()
	return u
}

// take hands over the pixels of t and makes room for the next picture. ok is false when no worker has started t, which the caller then decodes itself: waiting could last forever, as all slots may hold pictures it uploads later.
func (u *unpackAhead) take(t *Texture) (buf render3d.PixelBuffer, ok bool, err error) {
	if u == nil {
		return render3d.PixelBuffer{}, false, nil
	}
	u.mu.Lock()
	job := u.jobs[t]
	delete(u.jobs, t)
	started := job != nil && job.done != nil
	u.mu.Unlock()
	if !started {
		return render3d.PixelBuffer{}, false, nil
	}
	<-job.done
	<-u.slots
	return job.buf, true, job.err
}

// stop ends the decoding of pictures nobody took.
func (u *unpackAhead) stop() {
	if u != nil {
		close(u.quit)
	}
}
