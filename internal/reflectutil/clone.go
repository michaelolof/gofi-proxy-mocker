// Package reflectutil holds narrow reflection helpers shared by response
// resolution, fake-data merging, and field patching. It is not a general
// reflection toolkit.
package reflectutil

import "reflect"

// Clone deep-copies v, following pointers, interfaces, structs, slices,
// arrays, and maps. Cyclic graphs are handled safely: a pointer, slice, or
// map already being cloned is reused rather than recursed into again, so a
// cyclic value can never cause unbounded recursion. Channels and funcs copy
// by reference, since they carry no data of their own to isolate.
func Clone(v any) any {
	if v == nil {
		return nil
	}
	visited := make(map[visitKey]reflect.Value)
	return clone(reflect.ValueOf(v), visited).Interface()
}

type visitKey struct {
	ptr uintptr
	typ reflect.Type
}

func clone(v reflect.Value, visited map[visitKey]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		key := visitKey{ptr: v.Pointer(), typ: v.Type()}
		if existing, ok := visited[key]; ok {
			return existing
		}
		out := reflect.New(v.Type().Elem())
		visited[key] = out
		out.Elem().Set(clone(v.Elem(), visited))
		return out

	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(clone(v.Elem(), visited))
		return out

	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		// Shallow-copy first: this is the only way to correctly carry over
		// unexported fields (e.g. time.Time's internal fields), which
		// reflect cannot set individually. Deep-cloned exported fields
		// below then override their shallow-copied values.
		out.Set(v)
		for i := range v.NumField() {
			of := out.Field(i)
			if !of.CanSet() {
				continue
			}
			of.Set(clone(v.Field(i), visited))
		}
		return out

	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		key := visitKey{ptr: v.Pointer(), typ: v.Type()}
		if existing, ok := visited[key]; ok {
			return existing
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		visited[key] = out
		for i := range v.Len() {
			out.Index(i).Set(clone(v.Index(i), visited))
		}
		return out

	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			out.Index(i).Set(clone(v.Index(i), visited))
		}
		return out

	case reflect.Map:
		if v.IsNil() {
			return v
		}
		key := visitKey{ptr: v.Pointer(), typ: v.Type()}
		if existing, ok := visited[key]; ok {
			return existing
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		visited[key] = out
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(clone(iter.Key(), visited), clone(iter.Value(), visited))
		}
		return out

	default:
		// Scalars, chans, and funcs: reflect.Value already holds an
		// independent copy of the value header; nothing further to do.
		return v
	}
}
