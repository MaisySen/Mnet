package multies

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
)

// ErrBadJSON refuses a body that is not exactly the expected shape.
var ErrBadJSON = errors.New("invalid JSON body")

// DecodeStrict decodes one JSON value into out, which must point to a
// struct. Before encoding/json applies its permissive rules it refuses a
// duplicate key, a key that is not one of the struct's exact JSON names (the
// standard decoder would accept another letter case), a value of the wrong
// type and anything after the value. null is accepted only where a field can
// hold "absent": a pointer, a slice or a string (left empty). A missing
// required value is the caller's check.
func DecodeStrict(raw []byte, out any) error {
	t := reflect.TypeOf(out)
	if t == nil || t.Kind() != reflect.Pointer {
		return ErrBadJSON
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if !strictValue(d, t.Elem(), 0) {
		return ErrBadJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrBadJSON
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil {
		return ErrBadJSON
	}
	return nil
}

func strictValue(d *json.Decoder, t reflect.Type, depth int) bool {
	if depth > 16 {
		return false
	}
	nullable := false
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
		nullable = true
	}
	switch t.Kind() {
	case reflect.Slice, reflect.String:
		nullable = true
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	if token == nil {
		return nullable
	}
	switch t.Kind() {
	case reflect.Struct:
		if token != json.Delim('{') {
			return false
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" {
				continue
			}
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			fields[name] = f.Type
		}
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return false
			}
			field, exists := fields[name]
			if !exists {
				return false
			}
			seen[name] = true
			if !strictValue(d, field, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		for d.More() {
			if !strictValue(d, t.Elem(), depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	case reflect.String:
		_, ok := token.(string)
		return ok
	case reflect.Bool:
		_, ok := token.(bool)
		return ok
	case reflect.Int, reflect.Int64:
		_, ok := token.(float64)
		return ok
	}
	return false
}
