package emb

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"testing"
)

// decode reads JSON the way Page.JSON does.
func decode(t *testing.T, text string) any {
	t.Helper()
	var value any
	decoder := json.NewDecoder(bytes.NewReader([]byte(text)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestField(t *testing.T) {
	record := decode(t, `{"name": " Test ", "blank": " ", "id": 42, "big": 9007199254740993,
		"ratio": 1.5, "whole": 2.0, "exp": 1e3, "more": false, "items": [1], "place": {"city": "X"}, "none": null}`)

	if got, err := Field[string](record, "name"); got != "Test" || err != nil {
		t.Errorf("string: %q, %v", got, err)
	}
	if got, err := Field[int](record, "id"); got != 42 || err != nil {
		t.Errorf("int: %d, %v", got, err)
	}
	if got, err := Field[int64](record, "big"); got != 9007199254740993 || err != nil {
		t.Errorf("int64: %d, %v", got, err)
	}
	if got, err := Field[float64](record, "ratio"); got != 1.5 || err != nil {
		t.Errorf("float64: %v, %v", got, err)
	}
	if got, err := Field[float64](record, "id"); got != 42 || err != nil {
		t.Errorf("float64 from an integer: %v, %v", got, err)
	}
	if got, err := Field[bool](record, "more"); got || err != nil {
		t.Errorf("bool: %v, %v", got, err)
	}
	if got, err := Field[[]any](record, "items"); len(got) != 1 || err != nil {
		t.Errorf("list: %v, %v", got, err)
	}
	if got, err := Field[map[string]any](record, "place"); got["city"] != "X" || err != nil {
		t.Errorf("object: %v, %v", got, err)
	}
	// Values decoded by plain encoding/json hold float64 numbers.
	if got, err := Field[int](map[string]any{"id": float64(7)}, "id"); got != 7 || err != nil {
		t.Errorf("int from a float64: %d, %v", got, err)
	}

	wrong := map[string]func() error{
		"Expected blank to be a string":   func() error { _, err := Field[string](record, "blank"); return err },
		"Expected missing to be a string": func() error { _, err := Field[string](record, "missing"); return err },
		"Expected none to be a string":    func() error { _, err := Field[string](record, "none"); return err },
		"Expected id to be a string":      func() error { _, err := Field[string](record, "id"); return err },
		"Expected name to be an integer":  func() error { _, err := Field[int](record, "name"); return err },
		"Expected ratio to be an integer": func() error { _, err := Field[int](record, "ratio"); return err },
		"Expected whole to be an integer": func() error { _, err := Field[int](record, "whole"); return err },
		"Expected exp to be an integer":   func() error { _, err := Field[int](record, "exp"); return err },
		"Expected more to be an integer":  func() error { _, err := Field[int](record, "more"); return err },
		"Expected none to be an integer":  func() error { _, err := Field[int64](record, "none"); return err },
		"Expected name to be a number":    func() error { _, err := Field[float64](record, "name"); return err },
		"Expected id to be a boolean":     func() error { _, err := Field[bool](record, "id"); return err },
		"Expected missing to be a boolean": func() error {
			_, err := Field[bool](record, "missing")
			return err
		},
		"Expected place to be a list": func() error { _, err := Field[[]any](record, "place"); return err },
		"Expected none to be a list":  func() error { _, err := Field[[]any](record, "none"); return err },
		"Expected items to be an object": func() error {
			_, err := Field[map[string]any](record, "items")
			return err
		},
		"Expected half to be an integer": func() error {
			_, err := Field[int](map[string]any{"half": 0.5}, "half")
			return err
		},
	}
	for want, read := range wrong {
		if got := structureMessage(t, read()); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	for _, notAnObject := range []any{nil, []any{}, "name", json.Number("1")} {
		if _, err := Field[string](notAnObject, "name"); structureMessage(t, err) != "Expected name to be a string" {
			t.Errorf("record %#v: %v", notAnObject, err)
		}
	}
}

func TestPositiveID(t *testing.T) {
	if id, err := PositiveID(decode(t, `{"id": 12}`), "id"); id != 12 || err != nil {
		t.Errorf("got %d, %v", id, err)
	}
	for _, text := range []string{`{"id": true}`, `{"id": 0}`, `{"id": -1}`, `{"id": "1"}`, `{"id": null}`, `{}`, `[]`} {
		if _, err := PositiveID(decode(t, text), "id"); err == nil || !isStructureError(err) {
			t.Errorf("%s: got %v, want a *StructureError", text, err)
		}
	}
	if _, err := PositiveID(decode(t, `{"fileId": 0}`), "fileId"); structureMessage(t, err) != "Expected a positive fileId" {
		t.Errorf("zero: %v", err)
	}
}

func event(row any) (Meeting, error) {
	id := Must(PositiveID(row, "id"))
	if Must(Field[string](row, "body")) != "Council" {
		return Meeting{}, SkipRow
	}
	return Meeting{Title: Must(Field[string](row, "name")), Detail: "/events/" + strconv.Itoa(id)}, nil
}

func eventID(row any) (string, error) {
	id, err := PositiveID(row, "id")
	return strconv.Itoa(id), err
}

func TestCursorListing(t *testing.T) {
	rows := decode(t, `[
		{"id": 5, "body": "Council", "name": "Regular"},
		{"id": 6, "body": "Council"},
		{"id": 7, "body": "Council", "name": "Special"},
		{"id": 8, "body": "Library", "name": "Board"}
	]`).([]any)

	got, err := CursorListing(rows, true, event, eventID)
	want := Listing{
		Meetings:   []Meeting{{Title: "Regular", Detail: "/events/5"}, {Title: "Special", Detail: "/events/7"}},
		HasNext:    true,
		NextCursor: "8", // from the last row, though it was skipped
		Skipped:    1,
		Problems:   []Problem{{Row: 2, Detail: "Expected name to be a string"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("CursorListing = %+v, %v\nwant %+v", got, err, want)
	}

	never := func(any) (string, error) { t.Error("cursor read on a final page"); return "", nil }
	last, err := CursorListing(rows, false, event, never)
	if err != nil || last.HasNext || last.NextCursor != "" || len(last.Meetings) != 2 {
		t.Errorf("final page: %+v, %v", last, err)
	}
	empty, err := CursorListing(nil, false, event, never)
	if err != nil || empty.HasNext || len(empty.Meetings) != 0 {
		t.Errorf("empty final page: %+v, %v", empty, err)
	}

	if _, err := CursorListing(nil, true, event, eventID); structureMessage(t, err) != "No cursor row on a nonfinal page" {
		t.Errorf("no rows on a nonfinal page: %v", err)
	}
	for _, blank := range []string{"", "  "} {
		_, err := CursorListing(rows, true, event, func(any) (string, error) { return blank, nil })
		if structureMessage(t, err) != "Missing next cursor" {
			t.Errorf("cursor %q: %v", blank, err)
		}
	}
	// The cursor function may use Must, and its error fails the page.
	_, err = CursorListing(rows, true, event, func(row any) (string, error) {
		return Must(Field[string](row, "token")), nil
	})
	if structureMessage(t, err) != "Expected token to be a string" {
		t.Errorf("cursor error: %v", err)
	}

	// Every row failed.
	_, err = CursorListing(rows[1:2], false, event, never)
	if got := structureMessage(t, err); got != "listing: none of 1 rows could be parsed; row 1: Expected name to be a string" {
		t.Errorf("every row failed: %s", got)
	}
	// Any other error fails the page.
	broken := errors.New("broken")
	_, err = CursorListing(rows, false, func(any) (Meeting, error) { return Meeting{}, broken }, never)
	if !errors.Is(err, broken) || isStructureError(err) {
		t.Errorf("another error: %v", err)
	}
}
