// Package doc reads the JSON files of Clarity as generic objects. The app passes unknown fields through, so the core
// keeps them as maps and reads the known ones with the lenient accessors below, which follow JavaScript semantics.
package doc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
)

type Doc = map[string]any

func Parse(data []byte) (any, error) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func ReadFile(file string) (any, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// ReadObject fails for anything but a JSON object.
func ReadObject(file string) (Doc, error) {
	value, err := ReadFile(file)
	if err != nil {
		return nil, err
	}
	object, ok := value.(Doc)
	if !ok {
		return nil, fmt.Errorf("%s is not a JSON object", file)
	}
	return object, nil
}

func Object(value any) (Doc, bool) {
	object, ok := value.(Doc)
	return object, ok
}

func Str(d Doc, key string) string {
	value, _ := d[key].(string)
	return value
}

func List(d Doc, key string) []any {
	value, _ := d[key].([]any)
	return value
}

func Objects(values []any) []Doc {
	var objects []Doc
	for _, value := range values {
		if object, ok := value.(Doc); ok {
			objects = append(objects, object)
		}
	}
	return objects
}

func Strings(values []any) []string {
	var texts []string
	for _, value := range values {
		if text, ok := value.(string); ok {
			texts = append(texts, text)
		}
	}
	return texts
}

func Contains(values []any, text string) bool {
	for _, value := range values {
		if value == text {
			return true
		}
	}
	return false
}

// Num is NaN for anything but a number, so that comparisons with it fail like with undefined in JavaScript.
func Num(d Doc, key string) float64 {
	value, ok := d[key].(float64)
	if !ok {
		return math.NaN()
	}
	return value
}

func IsFinite(value any) bool {
	number, ok := value.(float64)
	return ok && !math.IsInf(number, 0) && !math.IsNaN(number)
}

func Truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0 && !math.IsNaN(typed)
	default:
		return true
	}
}

func IsText(value any) bool {
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) != ""
}

// TextOr is the value if it is a non-blank string, otherwise the fallback.
func TextOr(value any, fallback any) any {
	if IsText(value) {
		return value
	}
	return fallback
}

func Copy(d Doc) Doc {
	copied := make(Doc, len(d))
	for key, value := range d {
		copied[key] = value
	}
	return copied
}

// Marshal writes indented JSON with a final newline and without escaping HTML characters, like JSON.stringify.
func Marshal(value any) ([]byte, error) { return encode(value, "  ") }

// MarshalLine writes JSON on one line with a final newline.
func MarshalLine(value any) ([]byte, error) { return encode(value, "") }

func encode(value any, indent string) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
