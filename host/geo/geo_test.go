package geo

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// hasRef finds a closure entry by its natural key. Never search on slug alone:
// six slugs name both a county and a city, so a slug-only match would silently
// answer about the wrong place.
func hasRef(refs []Ref, kind Kind, slug string) (Ref, bool) {
	for _, r := range refs {
		if r.Kind == kind && r.Slug == slug {
			return r, true
		}
	}
	return Ref{}, false
}

// wantRef asserts refs contains (kind, slug) with the expected Declared flag.
// Declared is not decoration: it is what a host renders as an agency's stated
// jurisdiction, so a place appearing with the wrong flag is a real defect even
// though the filter would still match.
func wantRef(t *testing.T, refs []Ref, kind Kind, slug string, declared bool) {
	t.Helper()
	r, ok := hasRef(refs, kind, slug)
	if !ok {
		t.Fatalf("closure missing %s:%s; got %s", kind, slug, formatRefs(refs))
	}
	if r.Declared != declared {
		t.Errorf("%s:%s Declared = %v, want %v", kind, slug, r.Declared, declared)
	}
}

func wantNoRef(t *testing.T, refs []Ref, kind Kind, slug string) {
	t.Helper()
	if _, ok := hasRef(refs, kind, slug); ok {
		t.Errorf("closure contains %s:%s, want it absent; got %s", kind, slug, formatRefs(refs))
	}
}

// formatRefs renders a closure compactly for failure messages, marking declared
// entries with a trailing asterisk.
func formatRefs(refs []Ref) string {
	parts := make([]string, 0, len(refs))
	for _, r := range refs {
		s := fmt.Sprintf("%s:%s", r.Kind, r.Slug)
		if r.Declared {
			s += "*"
		}
		parts = append(parts, s)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func mustClosure(t *testing.T, declaredCounties, declaredCities []string) []Ref {
	t.Helper()
	refs, err := Closure(declaredCounties, declaredCities)
	if err != nil {
		t.Fatalf("Closure(%v, %v) error: %v", declaredCounties, declaredCities, err)
	}
	return refs
}

// TestClosureSFMTA covers a declared city expanding upward and no further.
// Muni buses run into Daly City, but SFMTA's authority stops at the county
// line: the closure models governmental scope, not service area. A closure that
// grew from the service map would answer city=daly-city and be confidently
// wrong.
func TestClosureSFMTA(t *testing.T) {
	refs := mustClosure(t, nil, []string{"san-francisco"})

	wantRef(t, refs, City, "san-francisco", true)
	wantRef(t, refs, County, "san-francisco", false)
	wantNoRef(t, refs, City, "daly-city")

	if len(refs) != 2 {
		t.Errorf("closure size = %d, want 2; got %s", len(refs), formatRefs(refs))
	}
}

// TestClosureACTransit is the most important test in this package: it pins the
// ONE-PASS rule.
//
// AC Transit declares individual cities because its district covers only part
// of two counties. Each declared city adds its county as an ancestor, so
// county=alameda finds the agency — genuinely correct, part of Alameda County
// is in the district. But that added county is a LEAF. Feeding it back into the
// expansion would pull down every other city in Alameda and Contra Costa, and
// the agency would then answer city=livermore and city=alameda — precisely the
// claim the explicit city list exists to prevent.
//
// The exact-size assertion is the guard: a second pass would grow this closure
// from 5 entries to 35.
func TestClosureACTransit(t *testing.T) {
	refs := mustClosure(t, nil, []string{"berkeley", "oakland", "richmond"})

	wantRef(t, refs, City, "berkeley", true)
	wantRef(t, refs, City, "oakland", true)
	wantRef(t, refs, City, "richmond", true) // Richmond is Contra Costa, not Alameda
	wantRef(t, refs, County, "alameda", false)
	wantRef(t, refs, County, "contra-costa", false)

	wantNoRef(t, refs, City, "livermore")
	// The city of Alameda is in Alameda County and is NOT in AC Transit's
	// declared list. county:alameda being present must not drag it in — the
	// (kind, slug) collision makes this the easiest one to get wrong.
	wantNoRef(t, refs, City, "alameda")

	if len(refs) != 5 {
		t.Errorf("closure size = %d, want 5 (3 declared cities + 2 ancestor counties); got %s",
			len(refs), formatRefs(refs))
	}
}

// TestClosureBART covers declared counties expanding downward. Most cities in
// BART's three counties have no station; they are in the closure because the
// district's authority covers them, which is the whole reason the filter keys
// on jurisdiction rather than on service.
func TestClosureBART(t *testing.T) {
	declared := []string{"alameda", "contra-costa", "san-francisco"}
	refs := mustClosure(t, declared, nil)

	for _, slug := range declared {
		wantRef(t, refs, County, slug, true)
	}
	wantRef(t, refs, City, "fremont", false)
	wantRef(t, refs, City, "livermore", false)
	wantRef(t, refs, City, "san-francisco", false)

	// BART's district deliberately excludes San Mateo and Santa Clara despite
	// the line running through both.
	wantNoRef(t, refs, County, "san-mateo")
	wantNoRef(t, refs, City, "millbrae")
	wantNoRef(t, refs, City, "milpitas")

	want := len(declared)
	for _, slug := range declared {
		want += len(CitiesIn(slug))
	}
	if len(refs) != want { // 3 counties + 14 + 19 + 1 cities = 37
		t.Errorf("closure size = %d, want %d; got %s", len(refs), want, formatRefs(refs))
	}
}

// collidingSlugs are the six slugs that name both a county and a city. They are
// the reason every key, map and lookup here is (kind, slug).
var collidingSlugs = []string{"alameda", "napa", "san-francisco", "san-mateo", "santa-clara", "sonoma"}

// TestSlugCollisionsResolveAsBothKinds pins the slug collisions. Each of the six
// resolves to two distinct places, and the count is exact: a tenth county or a
// 102nd city introducing a seventh collision must fail here rather than be
// discovered when a filter returns the wrong agency.
func TestSlugCollisionsResolveAsBothKinds(t *testing.T) {
	for _, slug := range collidingSlugs {
		t.Run(slug, func(t *testing.T) {
			county, ok := LookupCounty(slug)
			if !ok {
				t.Fatalf("LookupCounty(%q) not found", slug)
			}
			city, ok := LookupCity(slug)
			if !ok {
				t.Fatalf("LookupCity(%q) not found", slug)
			}
			if county == city {
				t.Fatalf("LookupCounty(%q) and LookupCity(%q) returned the same place %+v", slug, slug, county)
			}
			if county.Kind != County || city.Kind != City {
				t.Errorf("kinds = %q/%q, want %q/%q", county.Kind, city.Kind, County, City)
			}
			if county.Name == city.Name {
				t.Errorf("county and city both named %q; the API renders these side by side", county.Name)
			}
			if county.ParentSlug != "" {
				t.Errorf("county %q ParentSlug = %q, want \"\"", slug, county.ParentSlug)
			}
			// Each of the six cities sits in the county it shares a slug with.
			if city.ParentSlug != slug {
				t.Errorf("city %q ParentSlug = %q, want %q", slug, city.ParentSlug, slug)
			}
		})
	}

	byKind := map[string]map[Kind]bool{}
	for _, p := range All() {
		if byKind[p.Slug] == nil {
			byKind[p.Slug] = map[Kind]bool{}
		}
		byKind[p.Slug][p.Kind] = true
	}
	var got []string
	for slug, kinds := range byKind {
		if len(kinds) > 1 {
			got = append(got, slug)
		}
	}
	if len(got) != len(collidingSlugs) {
		t.Errorf("cross-kind slug collisions = %d %v, want %d %v", len(got), got, len(collidingSlugs), collidingSlugs)
	}
}

// TestClosureCountyExpandsToCities checks the downward expansion for every
// county, so a county whose city list was transcribed short or long shows up
// here and not as an agency quietly missing from a filter.
func TestClosureCountyExpandsToCities(t *testing.T) {
	for _, slug := range CountySlugs() {
		t.Run(slug, func(t *testing.T) {
			refs := mustClosure(t, []string{slug}, nil)

			wantRef(t, refs, County, slug, true)
			for _, city := range CitiesIn(slug) {
				wantRef(t, refs, City, city.Slug, false)
			}
			if want := len(CitiesIn(slug)) + 1; len(refs) != want {
				t.Errorf("closure size = %d, want %d; got %s", len(refs), want, formatRefs(refs))
			}
		})
	}
}

// TestClosureDedupesPreferringDeclared covers a place reached both as a
// declaration and as an expansion. A validator may reject the input that
// produces this, but the expansion must not depend on any validator being
// that strict — a duplicated row would break a host's (agency, kind, slug) key,
// and a declared place downgraded to expanded would disappear from the rendered
// jurisdiction.
func TestClosureDedupesPreferringDeclared(t *testing.T) {
	t.Run("declared city also reached as a county's descendant", func(t *testing.T) {
		refs := mustClosure(t, []string{"marin"}, []string{"sausalito"})

		wantRef(t, refs, County, "marin", true)
		wantRef(t, refs, City, "sausalito", true) // declaration wins over expansion
		if want := len(CitiesIn("marin")) + 1; len(refs) != want {
			t.Errorf("closure size = %d, want %d; got %s", len(refs), want, formatRefs(refs))
		}
	})

	// The reverse order, which is where the flag gets clobbered rather than
	// duplicated: the declared county is visited first, then the declared city
	// re-adds its parent county as an ancestor with declared=false.
	t.Run("declared county also reached as a city's ancestor", func(t *testing.T) {
		refs := mustClosure(t, []string{"san-francisco"}, []string{"san-francisco"})

		wantRef(t, refs, County, "san-francisco", true)
		wantRef(t, refs, City, "san-francisco", true)
		if len(refs) != 2 {
			t.Errorf("closure size = %d, want 2; got %s", len(refs), formatRefs(refs))
		}
	})
}

// TestClosureStableOrder guards the property a re-sync depends on: the same
// declaration writes the same rows in the same order. The closure is assembled
// through a map, and Go randomizes map iteration on every range, so an
// implementation that emitted directly from the map would pass a single run and
// shuffle on the next.
func TestClosureStableOrder(t *testing.T) {
	declaredCounties := []string{"sonoma", "alameda", "marin"}
	declaredCities := []string{"san-jose", "daly-city", "vallejo", "san-francisco"}

	first := mustClosure(t, declaredCounties, declaredCities)
	for i := 0; i < 50; i++ {
		got := mustClosure(t, declaredCounties, declaredCities)
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("call %d differs:\n got %s\nwant %s", i, formatRefs(got), formatRefs(first))
		}
	}

	// Counties precede cities, and within each kind the order follows All() —
	// the same order a host seeds its stored places in.
	order := map[Ref]int{}
	for i, p := range All() {
		order[Ref{Kind: p.Kind, Slug: p.Slug}] = i
	}
	prev := -1
	sawCity := false
	for _, r := range first {
		if r.Kind == City {
			sawCity = true
		} else if sawCity {
			t.Fatalf("county %q emitted after a city; got %s", r.Slug, formatRefs(first))
		}
		i, ok := order[Ref{Kind: r.Kind, Slug: r.Slug}]
		if !ok {
			t.Fatalf("closure entry %s:%s is not in All()", r.Kind, r.Slug)
		}
		if i <= prev {
			t.Fatalf("closure is not in reference order at %s:%s; got %s", r.Kind, r.Slug, formatRefs(first))
		}
		prev = i
	}
}

// TestClosureUnknownSlug covers the caller that skipped config validation. A
// silently dropped slug would materialize a jurisdiction with holes in it and
// the agency would just stop answering a filter, with nothing to point at.
func TestClosureUnknownSlug(t *testing.T) {
	cases := []struct {
		name             string
		counties, cities []string
		wantSlug         string
	}{
		{"unknown county", []string{"alameda", "not-a-county"}, nil, "not-a-county"},
		{"unknown city", nil, []string{"oakland", "not-a-city"}, "not-a-city"},
		// Kind is part of the key, so a real slug offered at the wrong level is
		// just as unknown.
		{"city slug offered as a county", []string{"oakland"}, nil, "oakland"},
		{"county slug offered as a city", nil, []string{"marin"}, "marin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refs, err := Closure(tc.counties, tc.cities)
			if err == nil {
				t.Fatalf("Closure(%v, %v) = %s, want error", tc.counties, tc.cities, formatRefs(refs))
			}
			if !strings.Contains(err.Error(), tc.wantSlug) {
				t.Errorf("error %q does not name the offending slug %q", err, tc.wantSlug)
			}
			if refs != nil {
				t.Errorf("Closure returned %s alongside an error, want nil", formatRefs(refs))
			}
		})
	}
}

// TestClosureEmpty covers an agency with no declared jurisdiction. Omitting
// jurisdiction is legal and means "answered by no geo filter", so this is a
// routine path, not an edge case.
func TestClosureEmpty(t *testing.T) {
	for _, tc := range []struct {
		name             string
		counties, cities []string
	}{
		{"both nil", nil, nil},
		{"both empty", []string{}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs, err := Closure(tc.counties, tc.cities)
			if err != nil {
				t.Fatalf("Closure(%v, %v) error: %v", tc.counties, tc.cities, err)
			}
			if len(refs) != 0 {
				t.Fatalf("closure = %s, want empty", formatRefs(refs))
			}
			// Empty, not nil: callers range and bulk-insert over this, and the
			// repo's convention is that "none" is an empty collection.
			if refs == nil {
				t.Error("closure is nil, want an empty slice")
			}
		})
	}
}

// TestPlacesInvariants is the fact-check on the generated reference data. Every
// downstream layer — config validation, a host's seeded places and its
// per-agency (kind, slug) key — assumes these hold.
func TestPlacesInvariants(t *testing.T) {
	slugPattern := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

	var gotCounties, gotCities int
	seen := map[[2]string]bool{}
	sawCity := false
	for _, p := range All() {
		key := [2]string{string(p.Kind), p.Slug}
		if seen[key] {
			t.Errorf("duplicate (kind, slug) %s:%s in All()", p.Kind, p.Slug)
		}
		seen[key] = true

		if !slugPattern.MatchString(p.Slug) {
			t.Errorf("slug %q does not match %s", p.Slug, slugPattern)
		}
		if p.Name == "" {
			t.Errorf("%s:%s has an empty Name", p.Kind, p.Slug)
		}

		switch p.Kind {
		case County:
			gotCounties++
			if sawCity {
				t.Errorf("county %q appears after a city; All() must read counties-then-cities", p.Slug)
			}
			if p.ParentSlug != "" {
				t.Errorf("county %q ParentSlug = %q, want \"\"", p.Slug, p.ParentSlug)
			}
			if got, ok := LookupCounty(p.Slug); !ok || got != p {
				t.Errorf("LookupCounty(%q) = %+v, %v; want %+v, true", p.Slug, got, ok, p)
			}
		case City:
			gotCities++
			sawCity = true
			if _, ok := LookupCounty(p.ParentSlug); !ok {
				t.Errorf("city %q has unresolvable ParentSlug %q", p.Slug, p.ParentSlug)
			}
			if got, ok := LookupCity(p.Slug); !ok || got != p {
				t.Errorf("LookupCity(%q) = %+v, %v; want %+v, true", p.Slug, got, ok, p)
			}
		default:
			t.Errorf("%q has unknown kind %q", p.Slug, p.Kind)
		}
	}

	if gotCounties != 9 || gotCities != 101 {
		t.Errorf("All() = %d counties + %d cities, want 9 + 101", gotCounties, gotCities)
	}
	if got := len(CountySlugs()); got != gotCounties {
		t.Errorf("CountySlugs() = %d slugs, want %d", got, gotCounties)
	}

	// Per-county city counts, verified against the counties' own incorporation
	// lists. A transcription slip shows up here as a specific county rather
	// than as an off-by-one in the total.
	t.Run("city counts per county", func(t *testing.T) {
		want := map[string]int{
			"alameda":       14,
			"contra-costa":  19,
			"marin":         11,
			"napa":          5,
			"san-francisco": 1,
			"san-mateo":     20,
			"santa-clara":   15,
			"solano":        7,
			"sonoma":        9,
		}
		if len(want) != len(CountySlugs()) {
			t.Fatalf("expectation table covers %d counties, reference set has %d", len(want), len(CountySlugs()))
		}
		total := 0
		for _, slug := range CountySlugs() {
			got := len(CitiesIn(slug))
			total += got
			if got != want[slug] {
				t.Errorf("CitiesIn(%q) = %d cities, want %d", slug, got, want[slug])
			}
		}
		if total != gotCities {
			t.Errorf("CitiesIn totals %d, All() has %d cities", total, gotCities)
		}
	})
}

// TestCountySlugsAndAllReturnCopies pins the defensive copies in these two
// accessors. Both hand out slices over package-level state that init() builds
// once; a caller sorting or truncating the result in place would corrupt the
// reference set for the rest of the process, and nothing would report it. Note
// CitiesIn deliberately does NOT copy — it is documented as shared.
func TestCountySlugsAndAllReturnCopies(t *testing.T) {
	t.Run("CountySlugs", func(t *testing.T) {
		want := CountySlugs()[0]
		mutated := CountySlugs()
		mutated[0] = "clobbered"
		if got := CountySlugs()[0]; got != want {
			t.Fatalf("CountySlugs()[0] = %q after mutating a previous result, want %q", got, want)
		}
	})

	t.Run("All", func(t *testing.T) {
		want := All()[0]
		mutated := All()
		mutated[0] = Place{Kind: County, Slug: "clobbered", Name: "Clobbered"}
		if got := All()[0]; got != want {
			t.Fatalf("All()[0] = %+v after mutating a previous result, want %+v", got, want)
		}
	})
}
