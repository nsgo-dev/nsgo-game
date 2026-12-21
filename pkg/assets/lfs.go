package assets

import (
	"context"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo/core"
)

// explainDecodeFailure runs on the engine goroutine after the platform failed to decode a sound or image, and calls report there with the unfetched-content error lfs.ContentErrorFile returns for uri when the source is a Git LFS pointer, or with nil when it is not or cannot be read, so the caller reports its own decode error. data holds the source's bytes when the manager had them; otherwise uri is read with readFn off the engine goroutine. The read happens only after a decode failed, so loading media whose content was fetched costs nothing extra.
func (m *Manager) explainDecodeFailure(ctx context.Context, readFn func(context.Context, string) ([]byte, error), data []byte, uri string, report func(lfsErr error)) {
	if len(data) > 0 || uri == "" {
		report(lfs.ContentErrorFile(uri, data))
		return
	}
	go func() {
		var lfsErr error
		if head, err := readFn(ctx, uri); err == nil {
			lfsErr = lfs.ContentErrorFile(uri, head)
		}
		m.postWithCleanup(nil, func() { report(lfsErr) })
	}()
}

// imageSourceURI returns the URI the platform loads for img at ratio: the scaled variant core.PickImageScale picks when img declares scales, and img.URI otherwise.
func imageSourceURI(img core.ImageSource, ratio float32) string {
	if img.Scales != 0 && ratio > 0 {
		if picked := core.PickImageScale(img, ratio); picked.URI != "" {
			return picked.URI
		}
	}
	return img.URI
}
