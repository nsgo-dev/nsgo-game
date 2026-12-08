package gamecli

import (
	"regexp"
	"sync"
)

// lazyRegexp defers regexp.MustCompile until first use so CLI startup pays zero regex NFA allocation.
type lazyRegexp struct {
	once    sync.Once
	pattern string
	re      *regexp.Regexp
}

func (l *lazyRegexp) get() *regexp.Regexp {
	l.once.Do(func() {
		l.re = regexp.MustCompile(l.pattern)
	})
	return l.re
}

func (l *lazyRegexp) MatchString(s string) bool {
	return l.get().MatchString(s)
}

func (l *lazyRegexp) ReplaceAllString(src, repl string) string {
	return l.get().ReplaceAllString(src, repl)
}

func (l *lazyRegexp) FindSubmatch(b []byte) [][]byte {
	return l.get().FindSubmatch(b)
}

func (l *lazyRegexp) FindAllSubmatch(b []byte, n int) [][][]byte {
	return l.get().FindAllSubmatch(b, n)
}
