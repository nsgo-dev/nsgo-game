package atomicfile

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// ERROR_SHARING_VIOLATION is returned for a file open without delete sharing.
const errorSharingViolation syscall.Errno = 32

// renameIn renames from over to inside root. Root.Rename can replace a file open with delete sharing, as the editor's background readers use; a reader without delete sharing can still prevent the replacement, so it is retried for a short while.
func renameIn(root *os.Root, from, to string) error {
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		err := root.Rename(from, to)
		if !errors.Is(err, errorSharingViolation) && !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return err
		}
		time.Sleep(min(left, 20*time.Millisecond))
	}
}
