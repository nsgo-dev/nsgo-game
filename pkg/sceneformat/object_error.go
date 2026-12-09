package sceneformat

import (
	"errors"
	"fmt"
)

// ErrMissingFrame reports a sprite whose atlas has no frame with the name the object's sprite.frame gives. Build, Instantiate and NewInstancePool return it inside an *ObjectError for the object, wrapped in a *FieldError whose Path ends at the object's sprite.frame; find it with errors.Is.
var ErrMissingFrame = errors.New("sceneformat: atlas has no such frame")

// ObjectError reports the object of a layer that a 2D Build, an instance build or a spawn was working on when it failed, so a caller can find the failing layer and object with errors.As instead of parsing the message. Err is the underlying failure, such as a missing atlas frame, a load error or a *FieldError with the field's document path.
type ObjectError struct {
	Layer  string // the layer's name
	Object string // the object's ID
	Err    error
}

// Error returns the message, naming the layer and object before Err's.
func (e *ObjectError) Error() string {
	return fmt.Sprintf("sceneformat: layer %q object %q: %v", e.Layer, e.Object, e.Err)
}

// Unwrap returns Err, so errors.Is and errors.As reach the underlying failure.
func (e *ObjectError) Unwrap() error { return e.Err }

// objectErr wraps err in an *ObjectError for the object with the given ID in the named layer.
func objectErr(layer, object string, err error) error {
	return &ObjectError{Layer: layer, Object: object, Err: err}
}

// missingFrameError reports that the atlas a sprite names has no frame of the given name; it matches ErrMissingFrame.
type missingFrameError struct{ atlas, frame string }

func (e *missingFrameError) Error() string {
	return fmt.Sprintf("atlas %q has no frame %q", e.atlas, e.frame)
}

func (e *missingFrameError) Is(target error) bool { return target == ErrMissingFrame }

// objectFieldError marks a failure at one field of an object, given by its steps below the object, such as ["sprite", "frame"]. The function that knows where the object sits in its document replaces it with a *FieldError at the full path (locateObjectField).
type objectFieldError struct {
	steps []string
	err   error
}

func (e *objectFieldError) Error() string { return e.err.Error() }
func (e *objectFieldError) Unwrap() error { return e.err }

// objectFieldErr wraps err in an *ObjectError for the object, marked as a failure at the object's field below steps.
func objectFieldErr(layer, object string, err error, steps ...string) error {
	return objectErr(layer, object, &objectFieldError{steps: steps, err: err})
}

// locateObjectField replaces the objectFieldError err's *ObjectError carries with a *FieldError at the field's document path: path(oe.Object) followed by the field's steps. Where path returns nil (no document locates the object), the ObjectError carries the field's error itself. Any other error is returned unchanged.
func locateObjectField(err error, path func(object string) []string) error {
	oe, ok := errors.AsType[*ObjectError](err)
	if !ok {
		return err
	}
	ofe, ok := oe.Err.(*objectFieldError)
	if !ok {
		return err
	}
	oe.Err = ofe.err
	if p := path(oe.Object); p != nil {
		oe.Err = &FieldError{Path: append(p, ofe.steps...), Err: ofe.err}
	}
	return err
}

// docObjectPath returns the document path of the object with the given ID in doc, such as ["layers", "0", "objects", "2", "children", "1"], searching only layer li when li >= 0, or nil when there is no such object.
func docObjectPath(doc *SceneDoc, li int, id string) []string {
	for i := range doc.Layers {
		if li >= 0 && i != li {
			continue
		}
		if p := objectsPath([]string{"layers", smallItoa(i), "objects"}, doc.Layers[i].Objects, id); p != nil {
			return p
		}
	}
	return nil
}

func objectsPath(base []string, objs []ObjectDoc, id string) []string {
	for j := range objs {
		p := at(base, smallItoa(j))
		if objs[j].ID == id {
			return p
		}
		if found := objectsPath(at(p, "children"), objs[j].Children, id); found != nil {
			return found
		}
	}
	return nil
}
