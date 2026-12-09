package sceneformat

import "fmt"

// ObjectError reports the object of a layer that a 2D Build, an instance build or a spawn was working on when it failed, so a caller can find the failing layer and object with errors.As instead of parsing the message. Err is the underlying failure, such as a missing atlas frame, a load error or a *FieldError with the field's document path.
type ObjectError struct {
	Layer  string // the layer's name
	Object string // the object's ID
	Err    error
}

func (e *ObjectError) Error() string {
	return fmt.Sprintf("sceneformat: layer %q object %q: %v", e.Layer, e.Object, e.Err)
}

func (e *ObjectError) Unwrap() error { return e.Err }

// objectErr wraps err in an *ObjectError for the object with the given ID in the named layer.
func objectErr(layer, object string, err error) error {
	return &ObjectError{Layer: layer, Object: object, Err: err}
}
