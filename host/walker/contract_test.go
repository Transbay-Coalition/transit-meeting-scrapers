package walker

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

type schema struct {
	Required   []string          `json:"required"`
	Properties map[string]schema `json:"properties"`
	Defs       map[string]schema `json:"$defs"`
	Enum       []string          `json:"enum"`
}

func readSchema(t *testing.T, name string) schema {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../docs/schema", name))
	if err != nil {
		t.Fatal(err)
	}
	var s schema
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func jsonFields(v any) []string {
	var names []string
	typ := reflect.TypeOf(v)
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s schema) fields() []string {
	var names []string
	for name := range s.Properties {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// The walker rejects a response field it does not declare, so the schema and
// the decoder must name the same fields: one in the schema alone would fail
// every page that uses it.
func TestSchemaMatchesDecoder(t *testing.T) {
	s := readSchema(t, "response.schema.json")
	for name, tc := range map[string]struct {
		schema schema
		wire   any
	}{
		"response": {s, response{}},
		"listing":  {s.Defs["listing"], listing{}},
		"problem":  {s.Defs["problem"], rowProblem{}},
		"row":      {s.Defs["row"], row{}},
		"detail":   {s.Defs["detail"], detail{}},
		"document": {s.Defs["document"], document{}},
	} {
		if got, want := jsonFields(tc.wire), tc.schema.fields(); !slices.Equal(got, want) {
			t.Errorf("%s: the decoder reads %v, the schema defines %v", name, got, want)
		}
	}

	// Every kind in the schema is one the walker records.
	c := Adapter{}
	page, _ := url.Parse(origin)
	kinds := s.Defs["document"].Properties["kind"].Enum
	if len(kinds) < 2 {
		t.Fatalf("kinds in the schema: %v", kinds)
	}
	for _, kind := range kinds {
		if _, err := c.artifact(document{Key: "k", Href: "/f", Kind: meeting.Kind(kind)}, page, time.Time{}); err != nil {
			t.Errorf("kind %q is in the schema: %v", kind, err)
		}
	}
}

// The host sends every field the request schema requires, and no other.
func TestSchemaMatchesRequest(t *testing.T) {
	s := readSchema(t, "request.schema.json")
	if got, want := jsonFields(request{}), s.fields(); !slices.Equal(got, want) {
		t.Errorf("the host sends %v, the schema defines %v", got, want)
	}
	parser := &record{}
	cfg := tenant()
	cfg.Params = nil
	c, err := New(cfg, parser, &unavailable{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CheckPage(t.Context(), "detail", nil); err == nil {
		t.Fatal("the recorded parser answers with a listing")
	}
	for _, name := range s.Required {
		if _, sent := parser.request[name]; !sent {
			t.Errorf("request lacks required %q: %v", name, parser.request)
		}
	}
	if _, sent := parser.request["listing_parser"]; sent {
		t.Errorf("listing_parser sent for a detail page: %v", parser.request)
	}
}

// Both SDKs must write exactly the shared vectors' responses, so decoding
// each one proves that neither SDK writes a field the walker rejects.
func TestSharedVectorsDecode(t *testing.T) {
	paths, err := filepath.Glob("../../sdk/testdata/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no vectors: %v", err)
	}
	decoded := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			Role string          `json:"role"`
			Want json.RawMessage `json:"want"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatal(err)
		}
		if v.Want == nil {
			continue
		}
		decoded++
		if _, err := decode(v.Role, v.Want); err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
		}
	}
	if decoded == 0 {
		t.Fatal("no vector has a response to decode")
	}
}
