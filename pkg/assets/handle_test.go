package assets_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func parseFakeMap(_ context.Context, data []byte) (*fakeMap, error) {
	return &fakeMap{Name: string(data)}, nil
}

func TestAcquireSharesOneLoadAndClosesWithLastRelease(t *testing.T) {
	var (
		mgr                    *assets.Manager
		mapReads, atlasReads   atomic.Int32
		released               atomic.Int32
		mapA, mapB             *assets.Handle[*fakeMap]
		atlasA, atlasB         *assets.Handle[*sprite.Atlas]
		soundA, soundB         *assets.Handle[*audio.Sound]
		bytesA, bytesB         *assets.Handle[[]byte]
		callbacks              atomic.Int32
		callbackMap            *fakeMap
		releaseFake            = func(*fakeMap) { released.Add(1) }
		countCallback          = func(*fakeMap, error) { callbacks.Add(1) }
		callbackSawFirstHandle bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
			switch uri {
			case mapURI:
				mapReads.Add(1)
				return []byte("world-1"), nil
			case heroJSONURI:
				atlasReads.Add(1)
				return []byte(heroAtlasJSON), nil
			case fontURI:
				return []byte("font-bytes"), nil
			default:
				return nil, fmt.Errorf("unexpected uri %q", uri)
			}
		}))
		mapA = assets.AcquireCustom(mgr, mapURI, parseFakeMap, releaseFake, func(m *fakeMap, err error) {
			if err != nil {
				t.Errorf("first map: %v", err)
			}
			callbackMap = m
			callbackSawFirstHandle = mapA != nil
			callbacks.Add(1)
		})
		atlasA = mgr.AcquireAtlas(heroJSONURI, core.Src(heroPNGURI), nil)
		atlasB = mgr.AcquireAtlas(heroJSONURI, core.Src(heroPNGURI), nil)
		soundA = mgr.AcquireSound(audio.Source{URI: clickURI}, nil)
		soundB = mgr.AcquireSound(audio.Source{URI: clickURI}, nil)
		bytesA = mgr.AcquireBytes(fontURI, nil)
		return core.View{}
	}, envWithMedia()...)

	app.WaitUntil(time.Second, func() bool {
		return mapA.Done() && atlasA.Done() && soundA.Done() && bytesA.Done() && callbacks.Load() == 1
	})
	if !callbackSawFirstHandle {
		t.Fatal("done ran before AcquireCustom returned its handle")
	}
	if callbackMap != mapA.Value() || mapA.Value().Name != "world-1" {
		t.Fatalf("map value = %+v, callback got %+v", mapA.Value(), callbackMap)
	}

	// A later acquire of a loaded asset shares the value and still gets its callback.
	app.Post(func() {
		mapB = assets.AcquireCustom(mgr, mapURI, parseFakeMap, releaseFake, countCallback)
		bytesB = mgr.AcquireBytes(fontURI, nil)
	})
	app.WaitUntil(time.Second, func() bool { return callbacks.Load() == 2 })

	if mapReads.Load() != 1 || atlasReads.Load() != 1 {
		t.Fatalf("reads: map=%d atlas=%d, want 1 each", mapReads.Load(), atlasReads.Load())
	}
	if len(app.Sounds) != 1 {
		t.Fatalf("decoded %d sounds, want 1", len(app.Sounds))
	}
	if mapB.Value() != mapA.Value() || atlasB.Value() != atlasA.Value() || soundB.Value() != soundA.Value() {
		t.Fatal("handles to the same asset hold different values")
	}
	if !bytesB.Done() || string(bytesB.Value()) != "font-bytes" {
		t.Fatalf("shared bytes = %q", bytesB.Value())
	}

	app.Post(func() {
		mapA.Release()
		soundA.Release()
		atlasA.Release()
	})
	app.Settle()
	if released.Load() != 0 || app.Sounds[0].Unloaded {
		t.Fatalf("released one of two handles: map released=%d sound unloaded=%v", released.Load(), app.Sounds[0].Unloaded)
	}
	if mapA.Done() || mapA.Value() != nil || mapA.Err() != nil {
		t.Fatal("a released handle still reports its value")
	}
	if !mapB.Done() || mapB.Value() == nil || !atlasB.Done() || !soundB.Done() {
		t.Fatal("the remaining handle lost its value")
	}

	app.Post(func() {
		mapB.Release()
		mapB.Release()
		soundB.Release()
		atlasB.Release()
		bytesA.Release()
		bytesB.Release()
	})
	app.Settle()
	if released.Load() != 1 {
		t.Fatalf("custom release ran %d times, want 1", released.Load())
	}
	if !app.Sounds[0].Unloaded {
		t.Fatal("sound was not closed with its last handle")
	}

	// After the last release, acquiring again loads afresh.
	var again *assets.Handle[*fakeMap]
	app.Post(func() { again = assets.AcquireCustom(mgr, mapURI, parseFakeMap, releaseFake, nil) })
	app.WaitUntil(time.Second, func() bool { return again.Done() })
	if mapReads.Load() != 2 {
		t.Fatalf("map reads after reacquire = %d, want 2", mapReads.Load())
	}
}

func TestAcquireCustomKeysByValueType(t *testing.T) {
	var (
		mgr      *assets.Manager
		reads    atomic.Int32
		asMap    *assets.Handle[*fakeMap]
		asString *assets.Handle[string]
		asBytes  *assets.Handle[[]byte]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(func(context.Context, string) ([]byte, error) {
			reads.Add(1)
			return []byte("world-1"), nil
		}))
		asMap = assets.AcquireCustom(mgr, mapURI, parseFakeMap, nil, nil)
		asString = assets.AcquireCustom(mgr, mapURI, func(_ context.Context, b []byte) (string, error) { return string(b), nil }, nil, nil)
		asBytes = assets.AcquireCustom[[]byte](mgr, mapURI, nil, nil, nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return asMap.Done() && asString.Done() && asBytes.Done() })
	if reads.Load() != 3 {
		t.Fatalf("reads = %d, want one per value type", reads.Load())
	}
	if asMap.Value().Name != "world-1" || asString.Value() != "world-1" || string(asBytes.Value()) != "world-1" {
		t.Fatalf("values: %+v %q %q", asMap.Value(), asString.Value(), asBytes.Value())
	}

	var wrongType *assets.Handle[int]
	app.Post(func() { wrongType = assets.AcquireCustom[int](mgr, mapURI, nil, nil, nil) })
	app.WaitUntil(time.Second, func() bool { return wrongType.Err() != nil })
	if wrongType.Done() || wrongType.Value() != 0 {
		t.Fatal("a nil load into a non-[]byte type reported a value")
	}
}

func TestAcquireReleaseBeforeLoadCompletes(t *testing.T) {
	cancelGate := make(chan struct{})
	lateGate := make(chan struct{})
	var (
		mgr           *assets.Manager
		cancelled     atomic.Bool
		lateRead      atomic.Bool
		lateReleased  atomic.Int32
		callbackFired atomic.Bool
		sharedA       *assets.Handle[[]byte]
		sharedB       *assets.Handle[[]byte]
		cancellable   *assets.Handle[[]byte]
		late          *assets.Handle[*fakeMap]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
			switch uri {
			case "asset:cancellable":
				select {
				case <-ctx.Done():
					cancelled.Store(true)
					return nil, ctx.Err()
				case <-cancelGate:
					return []byte("cancellable"), nil
				}
			case "asset:ignores-ctx":
				// A reader that ignores ctx finishes after every handle is gone.
				<-lateGate
				lateRead.Store(true)
				return []byte("late"), nil
			default:
				return nil, fmt.Errorf("unexpected uri %q", uri)
			}
		}))
		fire := func(any, error) { callbackFired.Store(true) }
		sharedA = mgr.AcquireBytes("asset:cancellable", func(b []byte, err error) { fire(b, err) })
		sharedB = mgr.AcquireBytes("asset:cancellable", nil)
		late = assets.AcquireCustom(mgr, "asset:ignores-ctx", parseFakeMap, func(*fakeMap) { lateReleased.Add(1) }, func(m *fakeMap, err error) { fire(m, err) })
		return core.View{}
	})
	app.Settle()

	// Releasing one of two handles keeps the shared load running.
	app.Post(func() { sharedA.Release() })
	app.Settle()
	if cancelled.Load() {
		t.Fatal("releasing one of two handles cancelled the shared load")
	}
	// Releasing the last one cancels it.
	app.Post(func() {
		sharedB.Release()
		late.Release()
	})
	app.WaitUntil(time.Second, func() bool { return cancelled.Load() })

	close(lateGate)
	app.WaitUntil(time.Second, func() bool { return lateRead.Load() && lateReleased.Load() == 1 })
	app.Advance(50 * time.Millisecond)
	if callbackFired.Load() {
		t.Fatal("a done callback ran after its handle was released")
	}
	if late.Done() || late.Value() != nil || sharedB.Err() != nil {
		t.Fatal("a handle released mid-load reports a result")
	}

	// The cancelled entry is gone: a new acquire starts its own load.
	app.Post(func() { cancellable = mgr.AcquireBytes("asset:cancellable", nil) })
	close(cancelGate)
	app.WaitUntil(time.Second, func() bool { return cancellable.Done() })
	if string(cancellable.Value()) != "cancellable" {
		t.Fatalf("reacquired bytes = %q", cancellable.Value())
	}
}

func TestAcquireFailureIsNotCachedAndRetries(t *testing.T) {
	var (
		mgr    *assets.Manager
		fail   atomic.Bool
		reads  atomic.Int32
		first  *assets.Handle[[]byte]
		second *assets.Handle[[]byte]
		gotErr error
	)
	fail.Store(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(func(context.Context, string) ([]byte, error) {
			reads.Add(1)
			if fail.Load() {
				return nil, errors.New("offline")
			}
			return []byte("ok"), nil
		}))
		first = mgr.AcquireBytes(fontURI, func(_ []byte, err error) { gotErr = err })
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return first.Err() != nil && gotErr != nil })
	if first.Done() || first.Value() != nil {
		t.Fatal("a failed handle reports a value")
	}

	fail.Store(false)
	app.Post(func() { second = mgr.AcquireBytes(fontURI, nil) })
	app.WaitUntil(time.Second, func() bool { return second.Done() })
	if reads.Load() != 2 || string(second.Value()) != "ok" {
		t.Fatalf("reads=%d value=%q, want a fresh load after failure", reads.Load(), second.Value())
	}
	if first.Err() == nil {
		t.Fatal("the failed handle lost its error")
	}
	app.Post(func() {
		first.Release()
		second.Release()
	})
	app.Settle()
}

func TestAcquireDisposalClosesHeldAssets(t *testing.T) {
	var (
		shown    *core.Signal[bool]
		mgr      *assets.Manager
		released atomic.Int32
		custom   *assets.Handle[*fakeMap]
		sound    *assets.Handle[*audio.Sound]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shown = core.NewSignal(cx, true)
		return core.Show{
			When: shown.Get,
			Then: func(child *core.Scope) core.Node {
				mgr = assets.NewManager(child, assets.WithReadAsset(func(context.Context, string) ([]byte, error) {
					return []byte("world-1"), nil
				}))
				custom = assets.AcquireCustom(mgr, mapURI, parseFakeMap, func(*fakeMap) { released.Add(1) }, nil)
				sound = mgr.AcquireSound(audio.Source{URI: clickURI}, nil)
				return core.View{}
			},
		}
	}, envWithMedia()...)
	app.WaitUntil(time.Second, func() bool { return custom.Done() && sound.Done() })

	app.Post(func() { shown.Set(false) })
	app.Settle()
	if released.Load() != 1 || !app.Sounds[0].Unloaded {
		t.Fatalf("after disposal: custom released=%d sound unloaded=%v", released.Load(), app.Sounds[0].Unloaded)
	}
	if custom.Done() || custom.Value() != nil {
		t.Fatal("a handle reports its value after disposal")
	}
	app.Post(func() {
		custom.Release()
		sound.Release()
	})
	app.Settle()
	if released.Load() != 1 {
		t.Fatalf("release after disposal closed the value again: %d", released.Load())
	}

	var late *assets.Handle[[]byte]
	app.Post(func() { late = mgr.AcquireBytes(fontURI, nil) })
	app.Settle()
	if !errors.Is(late.Err(), assets.ErrManagerDisposed) || late.Done() {
		t.Fatalf("acquire after disposal: err=%v done=%v", late.Err(), late.Done())
	}
	late.Release()
}

func TestAcquireAtlasKeysByImageSource(t *testing.T) {
	var (
		mgr          *assets.Manager
		reads        atomic.Int32
		plain, same  *assets.Handle[*sprite.Atlas]
		sized, newer *assets.Handle[*sprite.Atlas]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
			if uri != heroJSONURI {
				return nil, fmt.Errorf("unexpected uri %q", uri)
			}
			reads.Add(1)
			return []byte(heroAtlasJSON), nil
		}))
		withSize := core.Src(heroPNGURI)
		withSize.Size = core.Size{Width: 64, Height: 64}
		withVersion := core.Src(heroPNGURI)
		withVersion.Version = 2
		plain = mgr.AcquireAtlas(heroJSONURI, core.Src(heroPNGURI), nil)
		same = mgr.AcquireAtlas(heroJSONURI, core.Src(heroPNGURI), nil)
		sized = mgr.AcquireAtlas(heroJSONURI, withSize, nil)
		newer = mgr.AcquireAtlas(heroJSONURI, withVersion, nil)
		return core.View{}
	}, envWithMedia()...)

	app.WaitUntil(time.Second, func() bool { return plain.Done() && sized.Done() && newer.Done() })
	if reads.Load() != 3 {
		t.Fatalf("atlas reads = %d, want 3 (one per distinct image source)", reads.Load())
	}
	if same.Value() != plain.Value() {
		t.Fatal("two acquires of the same image source hold different atlases")
	}
	if sized.Value() == plain.Value() || sized.Value().Image.Size != (core.Size{Width: 64, Height: 64}) {
		t.Fatalf("an image source with its own Size shared another's atlas: %+v", sized.Value().Image)
	}
	if newer.Value() == plain.Value() || newer.Value().Image.Version != 2 {
		t.Fatalf("an image source with its own Version shared another's atlas: %+v", newer.Value().Image)
	}
}
