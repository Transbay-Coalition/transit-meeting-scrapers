package catalog

import (
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Placeholders the walker fills on each request. A param may not take one of
// these names, and they are valid only in listings[].url.
var reserved = map[string]bool{"page": true, "cursor": true, "seed": true, "from": true, "to": true, "year": true, "month": true, "month02": true}

var (
	paramName   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	placeholder = regexp.MustCompile(`\{[^{}]*\}`)
	// A value substituted into a hostname: one or more DNS labels.
	hostValue = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
)

// fullMatch compiles a param pattern so that it must match the whole value.
// No pattern accepts any value.
func fullMatch(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		pattern = `[\s\S]*`
	}
	return regexp.Compile("^(?:" + pattern + ")$")
}

func paramDeclProblems(params map[string]Param) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(params)) {
		p := params[name]
		if !paramName.MatchString(name) {
			out = append(out, fmt.Sprintf("param %q: names are lowercase letters, digits and underscores", name))
		}
		if reserved[name] {
			out = append(out, fmt.Sprintf("param %q: the name is reserved for a walker placeholder", name))
		}
		switch p.Type {
		case TypeString, TypeInt, TypeStringList, TypeIntList, TypePath, TypePathList:
		default:
			out = append(out, fmt.Sprintf("param %q: type %q is not string, int, path, string_list, int_list or path_list", name, p.Type))
		}
		if _, err := fullMatch(p.Pattern); err != nil {
			out = append(out, fmt.Sprintf("param %q: pattern does not compile: %v", name, err))
		}
		if p.MinItems < 0 || (p.MinItems > 0 && !p.list()) {
			out = append(out, fmt.Sprintf("param %q: min_items applies to list types and cannot be negative", name))
		}
	}
	return out
}

// checkWith validates a source's `with` against the declared params and
// returns the values in the form sent to the parser: string, int, []string
// or []int. A path is a string.
func checkWith(params map[string]Param, with map[string]any) (map[string]any, []string) {
	values := map[string]any{}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(with)) {
		if _, ok := params[name]; !ok {
			out = append(out, fmt.Sprintf("with.%s: the scraper declares no such param", name))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(params)) {
		p := params[name]
		raw, ok := with[name]
		if !ok {
			if p.required() {
				out = append(out, fmt.Sprintf("with.%s: required", name))
			}
			continue
		}
		value, err := p.convert(raw)
		if err != nil {
			out = append(out, fmt.Sprintf("with.%s: %v", name, err))
			continue
		}
		values[name] = value
	}
	return values, out
}

func (p Param) convert(raw any) (any, error) {
	re, err := fullMatch(p.Pattern)
	if err != nil {
		return nil, err
	}
	text := func(v any) (string, error) {
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("expected a string, got %v (quote it if it is one)", v)
		}
		if s == "" || strings.TrimSpace(s) != s || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "", fmt.Errorf("%q is empty, padded or contains control characters", s)
		}
		if !p.path() {
			if !re.MatchString(s) {
				return "", fmt.Errorf("%q does not match %s", s, p.Pattern)
			}
			return s, nil
		}
		// A path is checked one segment at a time, so no pattern can let a
		// value climb out of its place in the URL.
		for _, segment := range strings.Split(s, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return "", fmt.Errorf(`%q is not a path of segments separated by "/": it has an empty, "." or ".." segment`, s)
			}
			if !re.MatchString(segment) {
				return "", fmt.Errorf("segment %q of %q does not match %s", segment, s, p.Pattern)
			}
		}
		return s, nil
	}
	integer := func(v any) (int, error) {
		var n int64
		switch v := v.(type) {
		case int:
			n = int64(v)
		case int64:
			n = v
		case uint64:
			if v > math.MaxInt64 {
				return 0, fmt.Errorf("%v is out of range", v)
			}
			n = int64(v)
		default:
			return 0, fmt.Errorf("expected an integer, got %v", v)
		}
		// JSON readers in other languages keep integers exact only this far.
		if n < -(1<<53) || n > 1<<53 {
			return 0, fmt.Errorf("%d is out of range", n)
		}
		if !re.MatchString(strconv.FormatInt(n, 10)) {
			return 0, fmt.Errorf("%d does not match %s", n, p.Pattern)
		}
		return int(n), nil
	}
	switch p.Type {
	case TypeString, TypePath:
		return text(raw)
	case TypeInt:
		return integer(raw)
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("expected a list, got %v", raw)
	}
	if len(items) < p.MinItems {
		return nil, fmt.Errorf("needs at least %d items, got %d", p.MinItems, len(items))
	}
	if p.Type != TypeIntList {
		list := make([]string, 0, len(items))
		for _, item := range items {
			s, err := text(item)
			if err != nil {
				return nil, err
			}
			if slices.Contains(list, s) {
				return nil, fmt.Errorf("%q is listed twice", s)
			}
			list = append(list, s)
		}
		return list, nil
	}
	list := make([]int, 0, len(items))
	for _, item := range items {
		n, err := integer(item)
		if err != nil {
			return nil, err
		}
		if slices.Contains(list, n) {
			return nil, fmt.Errorf("%d is listed twice", n)
		}
		list = append(list, n)
	}
	return list, nil
}

// Where a template is used decides how a substituted value is escaped.
type templateKind int

const (
	hostTemplate    templateKind = iota // document_hosts: all hostname
	baseTemplate                        // base_url: scheme://authority[/path][?query]
	listingTemplate                     // listings[].url: /path[?query]
)

type position int

const (
	inHost position = iota
	inPath
	inQuery
)

// positionAt reports which URL component offset i of tmpl falls in. Valid
// placeholder names contain none of the delimiters, so the raw template can
// be scanned.
func positionAt(tmpl string, kind templateKind, i int) position {
	start := 0
	switch kind {
	case hostTemplate:
		return inHost
	case baseTemplate:
		if scheme := strings.Index(tmpl, "://"); scheme >= 0 {
			start = scheme + 3
		}
		end := strings.IndexAny(tmpl[start:], "/?#")
		if end < 0 || i < start+end {
			return inHost
		}
		start += end
	}
	if q := strings.IndexByte(tmpl[start:], '?'); q >= 0 && i > start+q {
		return inQuery
	}
	return inPath
}

// placeholders calls visit for each {name} in tmpl and reports stray braces.
func placeholders(tmpl string, visit func(name string, start, end int) error) error {
	rest := placeholder.ReplaceAllString(tmpl, "")
	if strings.ContainsAny(rest, "{}") {
		return fmt.Errorf("unbalanced braces in %q", tmpl)
	}
	for _, loc := range placeholder.FindAllStringIndex(tmpl, -1) {
		if err := visit(tmpl[loc[0]+1:loc[1]-1], loc[0], loc[1]); err != nil {
			return err
		}
	}
	return nil
}

// templateProblems checks every placeholder of a scraper against its declared
// params, before any source supplies values.
func templateProblems(s *Scraper) []string {
	var out []string
	check := func(field, tmpl string, kind templateKind) {
		err := placeholders(tmpl, func(name string, start, _ int) error {
			if reserved[name] {
				if kind != listingTemplate {
					return fmt.Errorf("{%s} is valid only in a listing url", name)
				}
				return nil
			}
			p, ok := s.Params[name]
			if !ok {
				return fmt.Errorf("{%s} is not a declared param", name)
			}
			if positionAt(tmpl, kind, start) == inHost && (p.Type != TypeString || !p.required()) {
				return fmt.Errorf("{%s} is part of a hostname, so it must be a required string param", name)
			}
			return nil
		})
		if err != nil {
			out = append(out, fmt.Sprintf("%s: %v", field, err))
		}
	}
	check("base_url", s.BaseURL, baseTemplate)
	for i, host := range s.DocumentHosts {
		check(fmt.Sprintf("document_hosts[%d]", i), host, hostTemplate)
	}
	for i, l := range s.Listings {
		check(fmt.Sprintf("listings[%d].url", i), l.URL, listingTemplate)
		if l.Each == "" {
			continue
		}
		at := fmt.Sprintf("listings[%d].each", i)
		switch p, declared := s.Params[l.Each]; {
		case !declared:
			out = append(out, fmt.Sprintf("%s: %q is not a declared param", at, l.Each))
		case !p.list():
			out = append(out, fmt.Sprintf("%s: %q is a %s param, and a listing is repeated over a list", at, l.Each, p.Type))
		case !strings.Contains(l.URL, "{"+l.Each+"}"):
			out = append(out, fmt.Sprintf("%s: the url has no {%s}, so every repeat would be the same page", at, l.Each))
		}
	}
	if strings.ContainsAny(s.GranicusByDate, "{}") {
		out = append(out, "granicus_by_date: placeholders are not supported")
	}
	return out
}

// expand substitutes param values into tmpl. Lists join with commas. A value
// is escaped for the component it lands in; a hostname cannot be escaped, so
// there the value must already be one. A value whose declared type is a path
// keeps its "/" separators in a URL path and has each segment escaped.
// Walker placeholders are left alone.
func expand(tmpl string, kind templateKind, values map[string]any, params map[string]Param) (string, error) {
	var b strings.Builder
	last := 0
	err := placeholders(tmpl, func(name string, start, end int) error {
		if reserved[name] && kind == listingTemplate {
			return nil
		}
		var items []string
		switch v := values[name].(type) {
		case nil: // an optional param the source left out
		case string:
			items = []string{v}
		case int:
			items = []string{strconv.Itoa(v)}
		case []string:
			items = v
		case []int:
			for _, n := range v {
				items = append(items, strconv.Itoa(n))
			}
		default:
			return fmt.Errorf("{%s}: unsupported value %v", name, v)
		}
		pos := positionAt(tmpl, kind, start)
		escaped := make([]string, len(items))
		for i, item := range items {
			switch pos {
			case inHost:
				if params[name].path() || !hostValue.MatchString(item) {
					return fmt.Errorf("{%s}: %q cannot be part of a hostname", name, item)
				}
				escaped[i] = item
			case inPath:
				if params[name].path() {
					segments := strings.Split(item, "/")
					for j, segment := range segments {
						segments[j] = url.PathEscape(segment)
					}
					escaped[i] = strings.Join(segments, "/")
				} else {
					escaped[i] = url.PathEscape(item)
				}
			default:
				escaped[i] = url.QueryEscape(item)
			}
		}
		if pos == inHost && len(escaped) != 1 {
			return fmt.Errorf("{%s}: a hostname needs exactly one value", name)
		}
		b.WriteString(tmpl[last:start])
		b.WriteString(strings.Join(escaped, ","))
		last = end
		return nil
	})
	if err != nil {
		return "", err
	}
	b.WriteString(tmpl[last:])
	return b.String(), nil
}
