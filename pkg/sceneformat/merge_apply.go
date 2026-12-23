package sceneformat

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// sceneConflictRoots lists the first segment of every scene-scope field path Merge reports. Paths below camera, environment, lighting2d and parameterValues follow the YAML field names of CameraDoc, EnvironmentDoc, Lighting2DDoc and the nested parameter value maps; dataLayers.<name> is handled by name.
var sceneConflictRoots = map[string]bool{
	"version":             true,
	"uid":                 true,
	"inherits":            true,
	"name":                true,
	"navMesh":             true,
	"lightmaps":           true,
	"virtualWidth":        true,
	"virtualHeight":       true,
	"backgroundColor":     true,
	"ambientColor":        true,
	"lighting2d":          true,
	"modulate":            true,
	"soundZoneDefaultBus": true,
	"camera":              true,
	"environment":         true,
	"render":              true,
	"physics3d":           true,
	"parameterValues":     true,
	"parameters":          true,
	"partition":           true,
}

// ApplyConflictField resolves the scene-scope conflict c in favor of src: it copies the value at c.Field from src into dst, using the field paths Merge reports. A value absent from src (a nil pointer, a missing map key or data layer) is removed from dst. The copied value shares no memory with src.
//
// It returns an error when c is not a scene-scope conflict, when c is a ConflictValidation conflict (which has no side to copy), or when c.Field is not a path Merge reports at scene scope.
func ApplyConflictField(dst, src *SceneDoc, c MergeConflict) error {
	if dst == nil || src == nil {
		return errors.New("sceneformat: apply conflict field: scene is nil")
	}
	if c.Scope != "scene" {
		return fmt.Errorf("sceneformat: apply conflict field: scope %q is not \"scene\"", c.Scope)
	}
	if c.Kind == ConflictValidation {
		return fmt.Errorf("sceneformat: apply conflict field: validation conflict at %q has no side to copy", c.Field)
	}
	if name, ok := strings.CutPrefix(c.Field, "dataLayers."); ok && name != "" {
		applyDataLayerFrom(dst, src, name)
		return nil
	}
	path := strings.Split(c.Field, ".")
	if !sceneConflictRoots[path[0]] {
		return unknownConflictField("scene", c.Field)
	}
	return applyFieldPath(reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem(), path, true, "scene", c.Field)
}

// ApplyObjectConflictField resolves an object-scope field conflict in favor of src: it copies the value at field (a MergeConflict.Field that Merge reported for the object) from src into dst. A value absent from src is removed from dst, and the copied value shares no memory with src.
//
// It returns an error for a path that names no ObjectDoc field, and for id and children, which Merge never reports as field conflicts.
func ApplyObjectConflictField(dst, src *ObjectDoc, field string) error {
	if dst == nil || src == nil {
		return errors.New("sceneformat: apply object conflict field: object is nil")
	}
	path := strings.Split(field, ".")
	if path[0] == "id" || path[0] == "children" {
		return unknownConflictField("object", field)
	}
	return applyFieldPath(reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem(), path, true, "object", field)
}

// ApplyConflictPath resolves a field conflict on a value of type T in favor of src: it copies the value at field, a MergeConflict.Field path that Merge reports below a T (such as "canvasGroup.alpha" or "limits.x.min" below an ObjectOverride, or "tilemap.width" below a LayerOverride), from src into dst and leaves the rest of dst as it is. An empty field copies all of src. A value absent from src is removed from dst, and the copied value shares no memory with src.
//
// It returns an error when T is not a struct type or field names no place below a T.
func ApplyConflictPath[T any](dst, src *T, field string) error {
	t := reflect.TypeFor[T]()
	if dst == nil || src == nil {
		return fmt.Errorf("sceneformat: apply conflict path: %s is nil", t)
	}
	if t.Kind() != reflect.Struct {
		return fmt.Errorf("sceneformat: apply conflict path: %s is not a struct", t)
	}
	var path []string
	if field != "" {
		path = strings.Split(field, ".")
	}
	return applyFieldPath(reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem(), path, true, t.Name(), field)
}

func unknownConflictField(scope, field string) error {
	return fmt.Errorf("sceneformat: apply conflict field: unknown %s field path %q", scope, field)
}

// applyDataLayerFrom replaces, removes or inserts the data layer named name in dst so it matches src. An inserted layer goes after the closest layer that precedes it in src and is already in dst.
func applyDataLayerFrom(dst, src *SceneDoc, name string) {
	byName := func(d DataLayerDoc) bool { return d.Name == name }
	si := slices.IndexFunc(src.DataLayers, byName)
	di := slices.IndexFunc(dst.DataLayers, byName)
	switch {
	case si < 0 && di >= 0:
		dst.DataLayers = slices.Delete(dst.DataLayers, di, di+1)
		if len(dst.DataLayers) == 0 {
			dst.DataLayers = nil
		}
	case si >= 0 && di >= 0:
		dst.DataLayers[di] = src.DataLayers[si]
	case si >= 0:
		at := 0
		for i := si - 1; i >= 0; i-- {
			prev := src.DataLayers[i].Name
			if j := slices.IndexFunc(dst.DataLayers, func(d DataLayerDoc) bool { return d.Name == prev }); j >= 0 {
				at = j + 1
				break
			}
		}
		dst.DataLayers = slices.Insert(dst.DataLayers, at, src.DataLayers[si])
	}
}

// applyFieldPath copies the value at path below src into the matching place below dst. Struct fields are matched by YAML name (a CSS color field brings its <name>Linear partner along), map entries by key (the longest dotted key present on either side, so keys that contain dots resolve). A nil pointer on either side ends the walk by copying src's whole value at that level. nilEmpty clears a map left empty by a removal, as Merge does for map fields; maps nested inside map[string]any values keep their emptied map.
func applyFieldPath(dst, src reflect.Value, path []string, nilEmpty bool, scope, field string) error {
	if len(path) == 0 {
		dst.Set(deepCopyValue(src))
		return nil
	}
	switch dst.Kind() {
	case reflect.Pointer:
		if dst.IsNil() || src.IsNil() {
			if !fieldPathExists(dst.Type().Elem(), path) {
				return unknownConflictField(scope, field)
			}
			dst.Set(deepCopyValue(src))
			return nil
		}
		return applyFieldPath(dst.Elem(), src.Elem(), path, true, scope, field)
	case reflect.Struct:
		i, ok := yamlFieldIndex(dst.Type(), path[0])
		if !ok {
			return unknownConflictField(scope, field)
		}
		if err := applyFieldPath(dst.Field(i), src.Field(i), path[1:], true, scope, field); err != nil {
			return err
		}
		// Merge reports a mutually exclusive color pair (color with colorLinear) as one conflict on the CSS field, so the linear half goes with it.
		if j, ok := yamlFieldIndex(dst.Type(), path[0]+"Linear"); ok && len(path) == 1 {
			dst.Field(j).Set(deepCopyValue(src.Field(j)))
		}
		return nil
	case reflect.Map:
		keyType := dst.Type().Key()
		if keyType.Kind() != reflect.String {
			return unknownConflictField(scope, field)
		}
		key, rest := conflictMapKey(dst, src, path)
		k := reflect.ValueOf(key).Convert(keyType)
		sv := src.MapIndex(k)
		if !sv.IsValid() {
			if !fieldPathExists(dst.Type().Elem(), rest) {
				return unknownConflictField(scope, field)
			}
			if dst.Len() > 0 {
				dst.SetMapIndex(k, reflect.Value{})
				if dst.Len() == 0 && nilEmpty {
					dst.Set(reflect.Zero(dst.Type()))
				}
			}
			return nil
		}
		dv := dst.MapIndex(k)
		if len(rest) == 0 || !dv.IsValid() {
			if !fieldPathExists(dst.Type().Elem(), rest) {
				return unknownConflictField(scope, field)
			}
			if dst.IsNil() {
				dst.Set(reflect.MakeMap(dst.Type()))
			}
			dst.SetMapIndex(k, deepCopyValue(sv))
			return nil
		}
		elem := reflect.New(dst.Type().Elem()).Elem()
		elem.Set(dv)
		if err := applyFieldPath(elem, sv, rest, true, scope, field); err != nil {
			return err
		}
		dst.SetMapIndex(k, elem)
		return nil
	case reflect.Interface:
		// Free-form values (parameter values, components, properties): descend only while both sides hold maps of the same type, otherwise take src's value whole.
		if dst.IsNil() || src.IsNil() || dst.Elem().Kind() != reflect.Map || dst.Elem().Type() != src.Elem().Type() {
			dst.Set(deepCopyValue(src))
			return nil
		}
		elem := reflect.New(dst.Elem().Type()).Elem()
		elem.Set(dst.Elem())
		if err := applyFieldPath(elem, src.Elem(), path, false, scope, field); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	default:
		return unknownConflictField(scope, field)
	}
}

// conflictMapKey picks the map key path starts with: the longest dotted prefix of path that either map holds, or path[0].
func conflictMapKey(dst, src reflect.Value, path []string) (string, []string) {
	keyType := dst.Type().Key()
	for j := len(path); j > 1; j-- {
		key := strings.Join(path[:j], ".")
		k := reflect.ValueOf(key).Convert(keyType)
		if src.MapIndex(k).IsValid() || dst.MapIndex(k).IsValid() {
			return key, path[j:]
		}
	}
	return path[0], path[1:]
}

// fieldPathExists reports whether path names a place below a value of type t: struct fields by YAML name, any key of a string-keyed map, anything inside an interface value.
func fieldPathExists(t reflect.Type, path []string) bool {
	for len(path) > 0 {
		switch t.Kind() {
		case reflect.Pointer:
			t = t.Elem()
		case reflect.Struct:
			i, ok := yamlFieldIndex(t, path[0])
			if !ok {
				return false
			}
			t = t.Field(i).Type
			path = path[1:]
		case reflect.Map:
			return t.Key().Kind() == reflect.String
		case reflect.Interface:
			return true
		default:
			return false
		}
	}
	return true
}

// yamlFieldIndex returns the index of t's exported field whose YAML name is name.
func yamlFieldIndex(t reflect.Type, name string) (int, bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if tag != "" && tag != "-" && tag == name {
			return i, true
		}
	}
	return 0, false
}

// deepCopyValue returns a copy of v that shares no pointers, slices or maps with it.
func deepCopyValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.New(v.Type().Elem())
		out.Elem().Set(deepCopyValue(v.Elem()))
		return out
	case reflect.Interface:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(deepCopyValue(v.Elem()))
		return out
	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := range v.Len() {
			out.Index(i).Set(deepCopyValue(v.Index(i)))
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), deepCopyValue(iter.Value()))
		}
		return out
	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		if v.CanInterface() {
			// Carries unexported fields over as they are; exported ones are deep-copied below.
			out.Set(v)
		}
		for i := range v.NumField() {
			if f := out.Field(i); f.CanSet() {
				f.Set(deepCopyValue(v.Field(i)))
			}
		}
		return out
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			out.Index(i).Set(deepCopyValue(v.Index(i)))
		}
		return out
	default:
		return v
	}
}
