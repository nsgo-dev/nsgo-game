//go:build !windows

package atomicfile

import "os"

func renameIn(root *os.Root, from, to string) error { return root.Rename(from, to) }
