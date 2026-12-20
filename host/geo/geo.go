// Package geo holds the reference geography a host's county and city filters
// resolve against: the nine Bay Area counties and their incorporated cities,
// and the rule for expanding an agency's declared jurisdiction into the flat
// set of places that jurisdiction answers for.
//
// The model is deliberately shallow — a county contains cities, and nothing
// nests further. Agencies declare a jurisdiction in config as whole counties,
// or as individual cities where the authority's boundary is narrower than a
// county; Closure turns either into the flat set of places a host stores.
//
// This package is the single definition of the reference set. Code that loads
// configuration validates jurisdiction slugs against it, and a host seeds its
// stored places from it, so there is no second copy to fall out of step. It
// has no dependencies, so any package that reads configuration can import it
// and reject a jurisdiction typo at load.
//
// One property to keep in mind everywhere: a slug is unique only within a
// kind. Six slugs name both a county and a city — alameda, napa,
// san-francisco, san-mateo, santa-clara, sonoma — so every lookup and map key
// here, and any key a host builds from these values, is on (kind, slug), never
// on slug alone.
package geo

import "fmt"

// Kind distinguishes the two levels of the hierarchy. A host may store the
// value, so the constants are a compatibility contract, not just a Go
// convenience.
type Kind string

const (
	County Kind = "county"
	City   Kind = "city"
)

// Place is one entry in the reference set. ParentSlug is the containing
// county's slug for a city, and "" for a county.
type Place struct {
	Kind       Kind
	Slug       string
	Name       string
	ParentSlug string
}

// Ref is one entry of a materialized jurisdiction closure: a place, plus
// whether config named it directly or expansion added it. Declared is what
// lets a host render "BART: Alameda, Contra Costa, San Francisco counties"
// instead of the thirty-odd cities the filter actually matches against.
type Ref struct {
	Kind     Kind
	Slug     string
	Declared bool
}

// county and city are the shapes places.go is written in.
type county struct {
	slug   string
	name   string
	cities []city
}

type city struct {
	slug string
	name string
}

var (
	countyBySlug   = map[string]Place{}
	cityBySlug     = map[string]Place{}
	citiesByCounty = map[string][]Place{}
	allPlaces      []Place
	countySlugs    []string
)

func init() {
	for _, c := range counties {
		p := Place{Kind: County, Slug: c.slug, Name: c.name}
		countyBySlug[c.slug] = p
		allPlaces = append(allPlaces, p)
		countySlugs = append(countySlugs, c.slug)
	}
	// Cities are appended after every county so allPlaces reads
	// counties-then-cities; Closure and any host that seeds stored places from
	// All both rely on that order being stable across runs.
	for _, c := range counties {
		for _, ct := range c.cities {
			p := Place{Kind: City, Slug: ct.slug, Name: ct.name, ParentSlug: c.slug}
			cityBySlug[ct.slug] = p
			citiesByCounty[c.slug] = append(citiesByCounty[c.slug], p)
			allPlaces = append(allPlaces, p)
		}
	}
}

// LookupCounty resolves a county slug. A slug that also names a city (there
// are six) resolves here to the county.
func LookupCounty(slug string) (Place, bool) {
	p, ok := countyBySlug[slug]
	return p, ok
}

// LookupCity resolves a city slug.
func LookupCity(slug string) (Place, bool) {
	p, ok := cityBySlug[slug]
	return p, ok
}

// CitiesIn returns the incorporated cities of a county, or nil if the slug
// names no county. The returned slice is shared; callers must not mutate it.
func CitiesIn(countySlug string) []Place {
	return citiesByCounty[countySlug]
}

// CountySlugs returns the nine county slugs in reference order. Used to make
// config validation errors actionable by listing what was expected.
func CountySlugs() []string {
	out := make([]string, len(countySlugs))
	copy(out, countySlugs)
	return out
}

// All returns every place, counties first then cities, in reference order.
// A host seeds its stored places from this, and the order guarantees a
// re-seed writes rows identically.
func All() []Place {
	out := make([]Place, len(allPlaces))
	copy(out, allPlaces)
	return out
}

// Closure expands a declared jurisdiction into the flat set of places a host
// stores and its county/city filters match against: every declared
// place, plus each declared place's descendants, plus each declared place's
// ancestors — computed in ONE pass over the declared input.
//
// The single pass is the whole semantic, and it is the easiest thing here to
// break by "improving". Expanding a declared CITY upward to its county is what
// lets AC Transit answer county=alameda: part of Alameda County is genuinely
// within its authority. Re-expanding that added county back DOWNWARD would
// pull in every other city in it, and AC Transit would then answer
// city=livermore — the exact claim the explicit city list was written to
// avoid. Ancestors are added as leaves and are never fed back in.
//
//	declared                       closure
//	-----------------------------  ------------------------------------------
//	counties: [alameda]            county:alameda            (declared)
//	                               city:oakland … (14 more)  (expanded)
//	cities:   [san-francisco]      city:san-francisco        (declared)
//	                               county:san-francisco      (expanded)
//	                               — and NOT city:daly-city
//	cities:   [berkeley, richmond] city:berkeley, city:richmond (declared)
//	                               county:alameda, county:contra-costa (expanded)
//	                               — and NOT city:livermore
//
// The result is deduplicated, and a place reached both ways keeps
// Declared=true. Order is stable — counties in reference order, then cities in
// reference order — so a re-sync writes identical rows.
//
// An unknown slug is an error rather than a silent drop. On a config that
// passed validation this cannot happen, but a caller that skips validation
// should fail loudly instead of materializing a jurisdiction with holes in it.
func Closure(declaredCounties, declaredCities []string) ([]Ref, error) {
	// key is (kind, slug) — never slug alone; six slugs name both levels.
	type key struct {
		kind Kind
		slug string
	}
	seen := map[key]bool{} // value: declared

	add := func(k Kind, slug string, declared bool) {
		kk := key{k, slug}
		// OR the flag: a place reached both as a declaration and as an
		// expansion is declared. A validator may reject the case that
		// produces this (a city listed alongside its own county), but the
		// expansion must not depend on any validator being that strict.
		seen[kk] = seen[kk] || declared
	}

	for _, slug := range declaredCounties {
		c, ok := LookupCounty(slug)
		if !ok {
			return nil, fmt.Errorf("geo: unknown county %q", slug)
		}
		add(County, c.Slug, true)
		// Descendants: a whole county covers every city inside it.
		for _, city := range CitiesIn(c.Slug) {
			add(City, city.Slug, false)
		}
	}

	for _, slug := range declaredCities {
		ct, ok := LookupCity(slug)
		if !ok {
			return nil, fmt.Errorf("geo: unknown city %q", slug)
		}
		add(City, ct.Slug, true)
		// Ancestor: part of the county is in scope, so a county filter finds
		// it. Added as a leaf — NOT re-expanded down to its other cities.
		add(County, ct.ParentSlug, false)
	}

	// Emit in reference order so the result is deterministic.
	out := make([]Ref, 0, len(seen))
	for _, p := range allPlaces {
		if declared, ok := seen[key{p.Kind, p.Slug}]; ok {
			out = append(out, Ref{Kind: p.Kind, Slug: p.Slug, Declared: declared})
		}
	}
	return out, nil
}
