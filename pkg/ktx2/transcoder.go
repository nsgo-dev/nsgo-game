package ktx2

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"time"
)

const (
	transcodeChunkBlocks     = 256
	transcodeParallelMinBlks = 4096
)

func parallelBlockWorkers(totalBlocks int) int {
	if totalBlocks < transcodeParallelMinBlks {
		return 1
	}
	w := runtime.GOMAXPROCS(0)
	if w <= 1 {
		return 1
	}
	if maxW := totalBlocks / 2048; maxW < w {
		w = maxW
	}
	return w
}

func canDirectTranscode(src, target Format) bool {
	if src != FormatUASTC && src != FormatETC1S {
		return false
	}
	switch target {
	case FormatASTC4x4, FormatBC7, FormatETC2, FormatETC2RGBA, FormatBC1, FormatBC3:
		return true
	default:
		return false
	}
}

func validateTargetFormat(target Format) (Format, error) {
	if target == "" {
		return FormatRGBA8, nil
	}
	if target == FormatETC1S {
		return "", errors.New("ktx2: transcoding to FormatETC1S is not supported")
	}
	switch target {
	case FormatRGBA8, FormatBC1, FormatBC3, FormatBC4, FormatBC5, FormatBC7, FormatETC2, FormatETC2RGBA, FormatEACR11, FormatEACRG11, FormatASTC4x4, FormatUASTC:
		return target, nil
	default:
		return "", fmt.Errorf("ktx2: unsupported target format %q", target)
	}
}

func transcodeUASTCWorker(src, dst []byte, target Format, start, end int, srgb, hasAlpha bool, wg *sync.WaitGroup) {
	defer wg.Done()
	transcodeUASTCBlocksRange(src, dst, target, start, end, srgb, hasAlpha)
}

func transcodeETC1SWorker(lb *etc1sLevelBlocks, dst []byte, target Format, start, end int, wg *sync.WaitGroup) {
	defer wg.Done()
	transcodeETC1SBlocksRange(lb, dst, target, start, end)
}

// transcodeLevelDirect transcodes every layer of level block by block: the layers' blocks lie back to back in the source and the target alike, so one run over all of them converts the whole level.
func (t *Texture) transcodeLevelDirect(level int, target Format) (Level, error) {
	lvl := t.Levels[level]
	layers := t.LayerCount()
	bw := (lvl.Width + 3) / 4
	bh := (lvl.Height + 3) / 4
	totalBlocks := bw * bh * layers
	dst := make([]byte, target.LevelByteSize(lvl.Width, lvl.Height)*layers)

	switch t.Format {
	case FormatUASTC:
		wantLen := FormatUASTC.LevelByteSize(lvl.Width, lvl.Height) * layers
		if len(lvl.Data) < wantLen {
			return Level{}, fmt.Errorf("ktx2: transcode level %d: ktx2: level truncated (%d bytes, need %d for %dx%d %s)", level, len(lvl.Data), wantLen, lvl.Width, lvl.Height, FormatUASTC)
		}
		if workers := parallelBlockWorkers(totalBlocks); workers > 1 {
			ensureUASTCTables()
			var wg sync.WaitGroup
			wg.Add(workers)
			for wi := range workers {
				start := (wi * totalBlocks) / workers
				end := ((wi + 1) * totalBlocks) / workers
				go transcodeUASTCWorker(lvl.Data, dst, target, start, end, t.SRGB, t.HasAlpha, &wg)
			}
			wg.Wait()
		} else {
			transcodeUASTCBlocksRange(lvl.Data, dst, target, 0, totalBlocks, t.SRGB, t.HasAlpha)
		}
		return Level{Width: lvl.Width, Height: lvl.Height, Data: dst}, nil
	case FormatETC1S:
		lb, err := t.decodeETC1SLevelBlocks(level)
		if err != nil {
			return Level{}, fmt.Errorf("ktx2: transcode level %d: %w", level, err)
		}
		if workers := parallelBlockWorkers(totalBlocks); workers > 1 {
			ensureETC1STables()
			var wg sync.WaitGroup
			wg.Add(workers)
			for wi := range workers {
				start := (wi * totalBlocks) / workers
				end := ((wi + 1) * totalBlocks) / workers
				go transcodeETC1SWorker(lb, dst, target, start, end, &wg)
			}
			wg.Wait()
		} else {
			transcodeETC1SBlocksRange(lb, dst, target, 0, totalBlocks)
		}
		return Level{Width: lvl.Width, Height: lvl.Height, Data: dst}, nil
	default:
		return Level{}, fmt.Errorf("ktx2: no direct transcoder from %s to %s", t.Format, target)
	}
}

// Transcoder incrementally transcodes every mip level of a [Texture], with every layer of a texture array, into a target format across multiple time-budgeted [Transcoder.Step] calls, so single-threaded targets such as js/wasm can spread work over several frames without freezing the page.
type Transcoder struct {
	tex       *Texture
	target    Format
	direct    bool
	cloneOnly bool

	out          []Level
	curLevel     int
	curBlock     int
	curLevelBlks int
	curETC1S     *etc1sLevelBlocks

	totalWork int
	doneWork  int
	done      bool
	err       error
}

// NewTranscoder validates t and target (applying the same format, dimension,
// and 256 MiB output limits as [Texture.Transcode]) and returns an incremental
// [Transcoder]. Call [Transcoder.Step] until it returns true, then retrieve
// the converted mip levels from [Transcoder.Levels].
func (t *Texture) NewTranscoder(target Format) (*Transcoder, error) {
	if t == nil {
		return nil, errors.New("ktx2: nil texture")
	}
	if t.faceCount() > 1 {
		return nil, errCubemapLevel
	}
	target, err := validateTargetFormat(target)
	if err != nil {
		return nil, err
	}

	if t.Format == target {
		return &Transcoder{
			tex:       t,
			target:    target,
			cloneOnly: true,
			out:       make([]Level, len(t.Levels)),
			totalWork: max(1, len(t.Levels)),
			done:      len(t.Levels) == 0,
		}, nil
	}

	var total uint64
	direct := canDirectTranscode(t.Format, target)
	layers := t.LayerCount()
	totalWork := 0
	for i, lvl := range t.Levels {
		if err := checkRGBALevelSize(lvl.Width, lvl.Height); err != nil {
			return nil, fmt.Errorf("ktx2: transcode level %d: %w", i, err)
		}
		total += uint64(target.LevelByteSize(lvl.Width, lvl.Height)) * uint64(layers)
		if direct {
			bw := (lvl.Width + 3) / 4
			bh := (lvl.Height + 3) / 4
			totalWork += bw * bh * layers
		} else {
			totalWork++
		}
	}
	if total > maxDecodedTextureBytes {
		return nil, fmt.Errorf("ktx2: transcode to %s produces %d bytes, over the %d-byte texture limit", target, total, maxDecodedTextureBytes)
	}

	return &Transcoder{
		tex:       t,
		target:    target,
		direct:    direct,
		out:       make([]Level, len(t.Levels)),
		totalWork: max(1, totalWork),
		done:      len(t.Levels) == 0,
	}, nil
}

// Step advances transcoding for up to budget and returns true once every mip
// level has finished (or an error has occurred). It always completes at least
// one chunk of work per call, even when budget <= 0, so callers cannot spin
// indefinitely on small budgets.
func (tr *Transcoder) Step(budget time.Duration) bool {
	if tr == nil {
		return true
	}
	if tr.done || tr.err != nil {
		return true
	}

	var deadline time.Time
	if budget > 0 {
		deadline = time.Now().Add(budget)
	}

	for {
		if tr.curLevel >= len(tr.tex.Levels) {
			tr.done = true
			return true
		}

		if tr.cloneOnly {
			lvl := tr.tex.Levels[tr.curLevel]
			tr.out[tr.curLevel] = Level{
				Width:  lvl.Width,
				Height: lvl.Height,
				Data:   slices.Clone(lvl.Data),
			}
			tr.curLevel++
			tr.doneWork++
		} else if !tr.direct {
			lvl, err := tr.tex.TranscodeLevel(tr.curLevel, tr.target)
			if err != nil {
				tr.err = err
				tr.done = true
				return true
			}
			tr.out[tr.curLevel] = lvl
			tr.curLevel++
			tr.doneWork++
		} else {
			if tr.curBlock == 0 {
				if err := tr.beginDirectLevel(tr.curLevel); err != nil {
					tr.err = err
					tr.done = true
					return true
				}
			}
			end := min(tr.curBlock+transcodeChunkBlocks, tr.curLevelBlks)
			lvl := tr.tex.Levels[tr.curLevel]
			dst := tr.out[tr.curLevel].Data
			if tr.tex.Format == FormatUASTC {
				transcodeUASTCBlocksRange(lvl.Data, dst, tr.target, tr.curBlock, end, tr.tex.SRGB, tr.tex.HasAlpha)
			} else {
				transcodeETC1SBlocksRange(tr.curETC1S, dst, tr.target, tr.curBlock, end)
			}
			tr.doneWork += end - tr.curBlock
			tr.curBlock = end
			if tr.curBlock >= tr.curLevelBlks {
				tr.curLevel++
				tr.curBlock = 0
				tr.curLevelBlks = 0
				tr.curETC1S = nil
			}
		}

		if tr.curLevel >= len(tr.tex.Levels) {
			tr.done = true
			return true
		}
		if budget <= 0 || !time.Now().Before(deadline) {
			return false
		}
	}
}

func (tr *Transcoder) beginDirectLevel(level int) error {
	lvl := tr.tex.Levels[level]
	layers := tr.tex.LayerCount()
	bw := (lvl.Width + 3) / 4
	bh := (lvl.Height + 3) / 4
	tr.curLevelBlks = bw * bh * layers

	switch tr.tex.Format {
	case FormatUASTC:
		wantLen := FormatUASTC.LevelByteSize(lvl.Width, lvl.Height) * layers
		if len(lvl.Data) < wantLen {
			return fmt.Errorf("ktx2: transcode level %d: ktx2: level truncated (%d bytes, need %d for %dx%d %s)", level, len(lvl.Data), wantLen, lvl.Width, lvl.Height, FormatUASTC)
		}
	case FormatETC1S:
		lb, err := tr.tex.decodeETC1SLevelBlocks(level)
		if err != nil {
			return fmt.Errorf("ktx2: transcode level %d: %w", level, err)
		}
		tr.curETC1S = lb
	}

	tr.out[level] = Level{
		Width:  lvl.Width,
		Height: lvl.Height,
		Data:   make([]byte, tr.target.LevelByteSize(lvl.Width, lvl.Height)*layers),
	}
	return nil
}

// Progress returns the fraction of transcoding work completed in [0, 1].
func (tr *Transcoder) Progress() float64 {
	if tr == nil {
		return 1
	}
	if tr.done && tr.err == nil {
		return 1
	}
	if tr.totalWork <= 0 {
		return 0
	}
	p := float64(tr.doneWork) / float64(tr.totalWork)
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

// Err returns the error that stopped transcoding, if any.
func (tr *Transcoder) Err() error {
	if tr == nil {
		return errors.New("ktx2: nil transcoder")
	}
	return tr.err
}

// Levels returns the transcoded mip levels once [Transcoder.Step] has returned
// true without error.
func (tr *Transcoder) Levels() ([]Level, error) {
	if tr == nil {
		return nil, errors.New("ktx2: nil transcoder")
	}
	if tr.err != nil {
		return nil, tr.err
	}
	if !tr.done {
		return nil, errors.New("ktx2: transcode not finished")
	}
	return tr.out, nil
}

// Result returns the completed []Level slice and any error, matching the
// incremental Stepper contract used by assets.Group.AddStepped.
func (tr *Transcoder) Result() (any, error) {
	return tr.Levels()
}
