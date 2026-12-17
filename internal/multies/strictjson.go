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

// DecodeAnswer decodes one answer from Multies into out, which must point to
// a struct. It is DecodeStrict made tolerant of additions, so that Multies
// can add a field before Mnet knows it without every answer counting as
// "unreachable": a key that is not one of the struct's JSON names is skipped
// together with its whole value. Still refused, as by DecodeStrict: a
// duplicate key anywhere (also inside a skipped value), a value of the wrong
// type, a broken value, anything after the value. Also refused: a key that
// differs from a known name only in letter case (encoding/json would fold it
// into the known field) and a field tagged mnet:"required" that is absent.
// Only exact known names reach encoding/json.
func DecodeAnswer(raw []byte, out any) error {
	t := reflect.TypeOf(out)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return ErrBadJSON
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var kept bytes.Buffer
	if !answerValue(d, t.Elem(), 0, &kept) {
		return ErrBadJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrBadJSON
	}
	dec := json.NewDecoder(bytes.NewReader(kept.Bytes()))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil {
		return ErrBadJSON
	}
	return nil
}

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

// maxAnswerDepth bounds nesting in an answer, skipped values included.
const maxAnswerDepth = 16

// answerValue checks one value against t and copies it to w, leaving out
// object keys t does not name.
func answerValue(d *json.Decoder, t reflect.Type, depth int, w *bytes.Buffer) bool {
	if depth > maxAnswerDepth {
		return false
	}
	if t == rawMessageType {
		// Kept as it is, for a reader of its own: a value there that is not
		// what was agreed must not make the rest of the answer unusable.
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return false
		}
		w.Write(raw)
		return true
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
		w.WriteString("null")
		return nullable
	}
	switch t.Kind() {
	case reflect.Struct:
		if token != json.Delim('{') {
			return false
		}
		type field struct {
			t        reflect.Type
			required bool
		}
		fields := map[string]field{}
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
			fields[name] = field{f.Type, f.Tag.Get("mnet") == "required"}
		}
		seen := map[string]bool{}
		w.WriteByte('{')
		first := true
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
			f, known := fields[name]
			if !known {
				for other := range fields {
					if strings.EqualFold(other, name) {
						return false
					}
				}
				if !skipValue(d, depth+1) {
					return false
				}
				continue
			}
			if !first {
				w.WriteByte(',')
			}
			first = false
			encoded, _ := json.Marshal(name)
			w.Write(encoded)
			w.WriteByte(':')
			if !answerValue(d, f.t, depth+1, w) {
				return false
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return false
		}
		for name, f := range fields {
			if f.required && !seen[name] {
				return false
			}
		}
		w.WriteByte('}')
		return true
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		w.WriteByte('[')
		first := true
		for d.More() {
			if !first {
				w.WriteByte(',')
			}
			first = false
			if !answerValue(d, t.Elem(), depth+1, w) {
				return false
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return false
		}
		w.WriteByte(']')
		return true
	case reflect.String:
		s, ok := token.(string)
		if !ok {
			return false
		}
		encoded, _ := json.Marshal(s)
		w.Write(encoded)
		return true
	case reflect.Bool:
		b, ok := token.(bool)
		if !ok {
			return false
		}
		if b {
			w.WriteString("true")
		} else {
			w.WriteString("false")
		}
		return true
	case reflect.Int, reflect.Int64:
		n, ok := token.(json.Number)
		if !ok {
			return false
		}
		w.WriteString(n.String())
		return true
	}
	return false
}

// skipValue reads one value of any type that is not kept, refusing what is
// refused everywhere else: a broken value, a duplicate key, too deep.
func skipValue(d *json.Decoder, depth int) bool {
	if depth > maxAnswerDepth {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
			if !skipValue(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !skipValue(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	case json.Delim('}'), json.Delim(']'):
		return false
	}
	return true
}
