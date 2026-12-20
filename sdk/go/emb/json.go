package emb

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Field returns record[key] as a T, or a *StructureError when record is not
// a JSON object, the key is absent or null, or the value has another type.
// record is a value decoded by Page.JSON into an any or a map[string]any.
//
// T is one of string, bool, int, int64, float64, []any (a JSON array) or
// map[string]any (a JSON object). A string is returned trimmed and must not
// be blank. An int must be written without a fraction or exponent.
func Field[T any](record any, key string) (T, error) {
	var zero T
	object, _ := record.(map[string]any)
	if value, ok := convert[T](object[key]); ok {
		return value, nil
	}
	return zero, StructureErrorf("Expected %s to be %s", key, typeName(zero))
}

func convert[T any](value any) (T, bool) {
	var out any
	var zero T
	switch any(zero).(type) {
	case string:
		text, _ := value.(string)
		if text = strings.TrimSpace(text); text == "" {
			return zero, false
		}
		out = text
	case int:
		n, ok := integer(value)
		if !ok || n < math.MinInt || n > math.MaxInt {
			return zero, false
		}
		out = int(n)
	case int64:
		n, ok := integer(value)
		if !ok {
			return zero, false
		}
		out = n
	case float64:
		switch number := value.(type) {
		case json.Number:
			f, err := number.Float64()
			if err != nil {
				return zero, false
			}
			out = f
		case float64:
			out = number
		default:
			return zero, false
		}
	default:
		out = value
	}
	typed, ok := out.(T)
	return typed, ok
}

// integer accepts a json.Number written as an integer, and a float64 holding
// one for values decoded without Page.JSON.
func integer(value any) (int64, bool) {
	switch number := value.(type) {
	case json.Number:
		n, err := strconv.ParseInt(number.String(), 10, 64)
		return n, err == nil
	case float64:
		if number != math.Trunc(number) || math.Abs(number) > 1<<53 {
			return 0, false
		}
		return int64(number), true
	}
	return 0, false
}

func typeName(zero any) string {
	switch zero.(type) {
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case int, int64:
		return "an integer"
	case float64:
		return "a number"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", zero)
}

// PositiveID returns record[key] as an integer greater than zero, or a
// *StructureError.
func PositiveID(record any, key string) (int, error) {
	id, err := Field[int](record, key)
	if err != nil {
		return 0, err
	}
	if id <= 0 {
		return 0, StructureErrorf("Expected a positive %s", key)
	}
	return id, nil
}

// CursorListing reads one page of a listing that pages by cursor. rows are
// the page's records in source order, and more says whether the source
// reports another page. parse is called for each row and its result is
// treated as HTMLListing treats it.
//
// With more set, cursor is called with the page's last row, kept or not, and
// returns the value for the next request. No rows, or a blank cursor, is then
// a *StructureError.
func CursorListing[R any](rows []R, more bool, parse func(row R) (Meeting, error), cursor func(last R) (string, error)) (Listing, error) {
	var out Listing
	for i, row := range rows {
		if err := out.add(i+1, func() (Meeting, error) { return parse(row) }); err != nil {
			return Listing{}, fmt.Errorf("row %d: %w", i+1, err)
		}
	}
	if err := out.unreadable("listing"); err != nil {
		return Listing{}, err
	}
	if !more {
		return out, nil
	}
	if len(rows) == 0 {
		return Listing{}, StructureErrorf("No cursor row on a nonfinal page")
	}
	next, err := catch(func() (string, error) { return cursor(rows[len(rows)-1]) })
	if err != nil {
		return Listing{}, err
	}
	if strings.TrimSpace(next) == "" {
		return Listing{}, StructureErrorf("Missing next cursor")
	}
	out.HasNext, out.NextCursor = true, next
	return out, nil
}
