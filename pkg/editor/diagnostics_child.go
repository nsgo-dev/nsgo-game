package editor

import (
	"context"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/diaglog"
)

// Child log streams, one per kind of child process the editor starts, appended to across runs by childLogWriter and packaged by Export Diagnostics.
const (
	// ChildLogAgent is the stream of the external agent runner's process output.
	ChildLogAgent = "agent"
	// ChildLogAssetBuild is the stream of asset builds.
	ChildLogAssetBuild = "asset-build"
	// ChildLogDeviceBuild is the stream of device builds and device runs.
	ChildLogDeviceBuild = "device-build"
	// ChildLogExport is the stream of exports.
	ChildLogExport = "export"
	// ChildLogReleaseBuild is the stream of release builds and publishing.
	ChildLogReleaseBuild = "release-build"
	// ChildLogCodeReview is the stream of code review test runs.
	ChildLogCodeReview = "code-review"
	// ChildLogPlaytest is the stream of headless playtests.
	ChildLogPlaytest = "playtest"
)

// childLogWriter returns an io.Writer that appends one child process's output to the named diagnostics stream, redacted through DiagnosticsRedactor at write time and again at export, so a diagnostics zip carries what a runner, build, export or playtest printed and none of what it must not. The writer for a stream is created once per editor and shared by every process of that kind, so concurrent runs of the same kind write whole interleaved lines; it is closed on Close. A stream that cannot be created writes nowhere rather than failing the child.
func (e *Editor) childLogWriter(stream string) io.Writer {
	if e == nil || stream == "" {
		return io.Discard
	}
	e.childLogsMu.Lock()
	defer e.childLogsMu.Unlock()
	if e.childLogs == nil {
		e.childLogs = map[string]*diaglog.Writer{}
	}
	if w, ok := e.childLogs[stream]; ok {
		return w
	}
	dir, err := e.diagnosticsLogDir()
	if err != nil {
		return io.Discard
	}
	w, err := diaglog.NewWriter(dir, stream, e.DiagnosticsRedactor(), 0, 0)
	if err != nil {
		return io.Discard
	}
	e.childLogs[stream] = w
	return w
}

// closeChildLogs closes every child process stream and drops them, so a later run opens fresh ones.
func (e *Editor) closeChildLogs() {
	if e == nil {
		return
	}
	e.childLogsMu.Lock()
	defer e.childLogsMu.Unlock()
	for name, w := range e.childLogs {
		_ = w.Close()
		delete(e.childLogs, name)
	}
}

// childOutputStreamWriter wraps one child process's output stream: every line travels to the stream's diagnostics log, redacted, and then to fn, so a diagnostics zip carries what the child printed. The line is written as the child produced it; a log write failure never reaches fn.
func (e *Editor) childOutputStreamWriter(stream string, fn func(string)) *outputStreamWriter {
	log := e.childLogWriter(stream)
	return newOutputStreamWriter(func(line string) {
		_, _ = log.Write([]byte(line + "\n"))
		fn(line)
	})
}

// loggingReleaseUploader tees an upload's progress lines into a diagnostics stream before they reach the editor's progress handler.
type loggingReleaseUploader struct {
	inner ReleaseUploader
	log   io.Writer
}

// Upload runs the inner uploader, writing every progress message to the log as it is reported.
func (u loggingReleaseUploader) Upload(ctx context.Context, req ReleaseUploadRequest, progress func(ReleaseUploadProgress)) (ReleaseUploadResult, error) {
	if u.log == nil {
		return u.inner.Upload(ctx, req, progress)
	}
	return u.inner.Upload(ctx, req, func(p ReleaseUploadProgress) {
		if p.Message != "" {
			_, _ = u.log.Write([]byte(p.Message + "\n"))
		}
		if progress != nil {
			progress(p)
		}
	})
}

// childTee returns w with a diagnostics stream appended, so every byte that reaches w also reaches the stream's log, redacted, without changing what w receives. Use it where a child's output already flows into a writer the editor consumes, such as a build runner's stdout.
func (e *Editor) childTee(stream string, w io.Writer) io.Writer {
	if e == nil || w == nil {
		return w
	}
	return io.MultiWriter(w, e.childLogWriter(stream))
}

// ChildLogWriter exposes one child process stream to another package, such as editormcp, whose playtest tool runs `go tool nsgo test` outside this package's files. It is childLogWriter with a wide door.
func (e *Editor) ChildLogWriter(stream string) io.Writer {
	return e.childLogWriter(stream)
}
