package scenemodel

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ObjectError reports the object Build was building when it failed, so a caller can find the failing layer and object with errors.As instead of parsing the message. Err is the underlying failure; it often wraps a *sceneformat.FieldError with the field's document path.
type ObjectError struct {
	Layer  string // the layer's name
	Object string // the object's ID
	Err    error
}

// Error returns the message, naming the layer and object before Err's.
func (e *ObjectError) Error() string {
	return fmt.Sprintf("scenemodel: layer %q object %q: %v", e.Layer, e.Object, e.Err)
}

// Unwrap returns Err, so errors.Is and errors.As reach the underlying failure.
func (e *ObjectError) Unwrap() error { return e.Err }

// objectFieldError records the object field responsible for a build failure.
// Build attaches the object's document path before returning the error.
type objectFieldError struct {
	field string
	path  []string
	err   error
}

func (e *objectFieldError) Error() string { return e.err.Error() }
func (e *objectFieldError) Unwrap() error { return e.err }

// materialBuildError marks a material load failure so model build errors can
// point at an object's material override instead of its model field.
type materialBuildError struct{ err error }

func (e *materialBuildError) Error() string { return e.err.Error() }
func (e *materialBuildError) Unwrap() error { return e.err }

func locateBuildError(err error, root []string) error {
	var oe *objectFieldError
	if errors.As(err, &oe) {
		if root == nil {
			return oe.err
		}
		path := append(slices.Clone(root), oe.field)
		path = append(path, oe.path...)
		return &sceneformat.FieldError{Path: path, Err: oe.err}
	}
	return locateCSGError(err, root)
}
