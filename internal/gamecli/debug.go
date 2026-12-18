package gamecli

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/godebug"
)

// delveAttachWriter passes everything written to it through to w and, whenever a complete line is Delve's listen announcement (printed on every build of nsgo dev -debug), prints the ready IDE attach configuration for the announced address to w.
type delveAttachWriter struct {
	w   io.Writer
	buf []byte
}

func newDelveAttachWriter(w io.Writer) *delveAttachWriter {
	return &delveAttachWriter{w: w}
}

func (w *delveAttachWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := string(w.buf[:i])
		w.buf = w.buf[i+1:]
		w.announce(line)
	}
	return n, err
}

// announce prints the attach configuration when line is Delve's listen announcement.
func (w *delveAttachWriter) announce(line string) {
	host, port, ok := godebug.ParseListenAddress(line)
	if !ok {
		return
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	fmt.Fprintf(w.w, "game dev: Delve is listening at %s; attach VS Code (the Go extension) or GoLand (a Go Remote configuration) with:\n%s\n", address, godebug.AttachConfigJSON(host, port))
}
