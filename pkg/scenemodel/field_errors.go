package scenemodel

import (
	"errors"
	"slices"

	"github.com/nsgo-dev/game/pkg/sceneformat"
)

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
