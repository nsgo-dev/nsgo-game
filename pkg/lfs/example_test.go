package lfs_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
)

func ExampleParsePointer() {
	p, ok := lfs.ParsePointer([]byte("version https://git-lfs.github.com/spec/v1\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\nsize 12\n"))
	fmt.Println(ok, p.Size)
	// Output: true 12
}
