package walker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// One call describes a single response. The host owns traversal and downloads.
type request struct {
	Version       int    `json:"version"`
	Parser        string `json:"parser"`
	ListingParser string `json:"listing_parser,omitempty"`
	URL           string `json:"url"`
	File          string `json:"file"`
	Format        string `json:"format"`
	RowFacts      bool   `json:"row_facts,omitempty"`
	// The source's `with` values. Always an object, so every language reads
	// params the same way whether or not the scraper declares any.
	Params map[string]any `json:"params"`
}

// The response half of docs/contract.md. decode rejects a field that is not
// declared here, so add a field in both places.
type response struct {
	Version        int        `json:"version"`
	Listing        *listing   `json:"listing"`
	Detail         *detail    `json:"detail"`
	Attachments    []document `json:"attachments"`
	StructureError string     `json:"structure_error"`
}

type listing struct {
	Skipped    uint         `json:"skipped,omitempty"`
	Meetings   []row        `json:"meetings"`
	HasNext    *bool        `json:"has_next"`
	NextCursor string       `json:"next_cursor"`
	Problems   []rowProblem `json:"problems,omitempty"`
}

// rowProblem is a listing row the parser could not read. Row counts from 1
// among the page's rows.
type rowProblem struct {
	Row    int    `json:"row"`
	Detail string `json:"detail"`
}

type row struct {
	Location      string     `json:"location,omitempty"`
	Cancelled     bool       `json:"cancelled,omitempty"`
	NoMeetingPage bool       `json:"no_meeting_page,omitempty"`
	Detail        string     `json:"detail"`
	Key           string     `json:"key"`
	Inline        *detail    `json:"inline_detail"`
	Title         string     `json:"title"`
	DateLabel     string     `json:"date_label"`
	Body          string     `json:"body"`
	LocalStart    string     `json:"local_start"`
	Documents     []document `json:"documents,omitempty"`
	Stamp         string     `json:"stamp"`
	// Page is the meeting's own page, on a row with Inline only.
	Page string `json:"page"`
}

// A malformed claim must also be visible to inspect and CountListing.
func (item row) invalidRowFacts() string {
	if item.NoMeetingPage && (item.Inline == nil || item.Detail != "" || item.Page != "") {
		return "no_meeting_page requires inline_detail without detail or page"
	}
	if item.Inline != nil && (item.Location != "" || item.Cancelled) {
		return "put location and cancelled in inline_detail on a complete row"
	}
	return ""
}

type detail struct {
	Key            string     `json:"key,omitempty"`
	Title          string     `json:"title"`
	TimeText       string     `json:"time_text"`
	Location       string     `json:"location"`
	Cancelled      bool       `json:"cancelled"`
	Documents      []document `json:"documents"`
	LocalStart     string     `json:"local_start"`
	SourceURL      string     `json:"source_url"`
	AttachmentsURL string     `json:"attachments_url"`
}

type document struct {
	ChangeToken string       `json:"change_token,omitempty"`
	Key         string       `json:"key"`
	Href        string       `json:"href"`
	Label       string       `json:"label"`
	Title       string       `json:"title"`
	ContentType string       `json:"content_type"`
	External    bool         `json:"external"`
	Item        string       `json:"item,omitempty"`
	Kind        meeting.Kind `json:"kind"`
}

// CheckPage tests a parser against a single response without following links.
func (c *Adapter) CheckPage(ctx context.Context, parser string, body []byte) error {
	if parser != "detail" && parser != "attachments" {
		_, err := c.CountListing(ctx, parser, body)
		return err
	}
	_, err := c.parse(ctx, parser, c.base.String(), body)
	return err
}

// ListingCounts is what a listing parser returned for one page.
type ListingCounts struct {
	Meetings int  // rows returned
	Skipped  int  // rows excluded on purpose
	Problems int  // rows that could not be read, and rows that break the meeting-page rule
	HasNext  bool // another page follows
}

// CountListing runs the named listing parser on a single response, as
// CheckPage does, and counts what it returned. A page the parser refused is
// an error. It holds the rows to what the first listing that uses the parser
// states about meeting pages, as a walk does.
func (c *Adapter) CountListing(ctx context.Context, parser string, body []byte) (ListingCounts, error) {
	for _, spec := range c.cfg.Listings {
		if parser == spec.Parser || (parser == "listing" && spec.Parser == "") {
			r, err := c.parse(ctx, "listing", c.base.String(), body, spec.Parser)
			if err != nil {
				return ListingCounts{}, err
			}
			return ListingCounts{Meetings: len(r.Listing.Meetings), Skipped: int(r.Listing.Skipped),
				Problems: len(r.Listing.Problems) + len(meetingPageProblems(spec, c.base.String(), r.Listing.Meetings)),
				HasNext:  *r.Listing.HasNext}, nil
		}
	}
	return ListingCounts{}, fmt.Errorf("unknown listing parser %q", parser)
}

// meetingPageProblems holds each row of a parsed listing page to what spec
// states about meeting pages, under the scope readListing uses: the page's
// URL and the row's place among the meetings the parser returned. It is not
// the walk's full account of a page: readListing drops a row it cannot use
// and reports that, and checks this rule only on the rows it keeps.
func meetingPageProblems(spec catalog.Listing, page string, meetings []row) []meeting.Problem {
	var problems []meeting.Problem
	for i, item := range meetings {
		if detail := checkMeetingPage(spec, item); detail != "" {
			problems = append(problems, meeting.Problem{Scope: fmt.Sprintf("%s meeting %d", page, i+1), Detail: detail})
		}
	}
	return problems
}

func (c *Adapter) parse(ctx context.Context, parser, url string, body []byte, listingParser ...string) (response, error) {
	f, err := os.CreateTemp(c.scratch, "page-*")
	if err != nil {
		return response{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	closeErr := f.Close()
	if err != nil {
		return response{}, err
	}
	if closeErr != nil {
		return response{}, closeErr
	}

	params := c.cfg.Params
	if params == nil {
		params = map[string]any{}
	}
	req := request{Version: 1, Parser: parser, URL: url, File: f.Name(), Params: params}
	switch parser {
	case "listing":
		req.RowFacts = true
		if len(listingParser) != 0 {
			req.ListingParser = listingParser[0]
		}
		for _, spec := range c.cfg.Listings {
			if spec.ParserName() == cmp.Or(req.ListingParser, "listing") {
				req.Format = spec.Format
				break
			}
		}
	case "detail":
		req.Format = c.cfg.DetailFormat
	case "attachments":
		req.Format = c.cfg.AttachmentsFormat
	}
	if req.Format == "" {
		req.Format = c.cfg.Format
	}
	in, err := json.Marshal(req)
	if err != nil {
		return response{}, err
	}
	run, cancel := context.WithTimeout(ctx, ParserTimeout)
	defer cancel()
	out, err := c.runner.Run(run, c.cfg.Scraper, in)
	if ctx.Err() != nil {
		return response{}, ctx.Err()
	}
	if err == nil && run.Err() != nil {
		err = run.Err()
	}
	if err == nil && len(out) > MaxParserOutput {
		err = fmt.Errorf("parser output exceeds %d bytes", MaxParserOutput)
	}
	if err != nil {
		return response{}, fmt.Errorf("%s %s: %w", parser, url, err)
	}

	result, err := decode(parser, out)
	if err != nil {
		return response{}, answerError{fmt.Errorf("%s %s: %w", parser, url, err)}
	}
	return result, nil
}

// answerError is a page the parser answered, with a structure_error or with a
// response the host cannot accept. The same page and parser give the same
// answer again, unlike a parser that crashed or ran out of time.
type answerError struct{ err error }

func (e answerError) Error() string { return e.err.Error() }
func (e answerError) Unwrap() error { return e.err }

// strictJSON decodes exactly one JSON value into v. A null anywhere, a field
// v does not declare and anything after the value are errors, so a misspelt
// field is reported instead of read as absent.
func strictJSON(data []byte, v any) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if path, found := findNull(value, "response"); found {
		return fmt.Errorf("%s is null: omit a field that has no value", path)
	}
	if err := exactFields(value, reflect.TypeOf(v), "response"); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// exactFields checks that every object key in value is spelt exactly as the
// json tag of a field of typ. encoding/json matches names without regard to
// case, which would read "Has_Next" as has_next.
func exactFields(value any, typ reflect.Type, path string) error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch v := value.(type) {
	case map[string]any:
		if typ.Kind() != reflect.Struct {
			return nil // the decoder reports the mismatch
		}
		fields := map[string]reflect.Type{}
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			fields[name] = typ.Field(i).Type
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			field, ok := fields[key]
			if !ok {
				for name := range fields {
					if strings.EqualFold(name, key) {
						return fmt.Errorf("unknown field %s.%s: field names are case-sensitive, and this one is %q", path, key, name)
					}
				}
				return fmt.Errorf("unknown field %s.%s", path, key)
			}
			if err := exactFields(v[key], field, path+"."+key); err != nil {
				return err
			}
		}
	case []any:
		if typ.Kind() != reflect.Slice {
			return nil
		}
		for i, item := range v {
			if err := exactFields(item, typ.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func findNull(value any, path string) (string, bool) {
	switch v := value.(type) {
	case nil:
		return path, true
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if at, found := findNull(v[key], path+"."+key); found {
				return at, true
			}
		}
	case []any:
		for i, item := range v {
			if at, found := findNull(item, fmt.Sprintf("%s[%d]", path, i)); found {
				return at, true
			}
		}
	}
	return "", false
}

// pageStructureError is a detail or attachments page its parser refused. It
// is meeting.ErrListStructureMissing to errors.Is, like a refused listing
// page, under a message that names the page it is about.
type pageStructureError struct{ parser, detail string }

func (e *pageStructureError) Error() string {
	return fmt.Sprintf("%s page missing expected structure: %s", e.parser, e.detail)
}

func (e *pageStructureError) Unwrap() error { return meeting.ErrListStructureMissing }

// structureError reports a page the parser refused with a structure_error.
func structureError(parser, detail string) error {
	if parser == "listing" {
		return fmt.Errorf("%w: %s", meeting.ErrListStructureMissing, detail)
	}
	return &pageStructureError{parser: parser, detail: detail}
}

func decode(parser string, data []byte) (response, error) {
	var r response
	if err := strictJSON(data, &r); err != nil {
		return response{}, fmt.Errorf("invalid parser output: %w", err)
	}
	if r.Version != 1 {
		return response{}, fmt.Errorf("unsupported response version %d", r.Version)
	}
	if r.StructureError != "" {
		return response{}, structureError(parser, r.StructureError)
	}
	// Omitted fields must not look like the last page or a meeting without files.
	switch parser {
	case "listing":
		if p := r.Listing; p != nil && p.Meetings != nil && p.HasNext != nil && r.Detail == nil && r.Attachments == nil {
			for _, problem := range p.Problems {
				if problem.Row < 1 || strings.TrimSpace(problem.Detail) == "" {
					return response{}, fmt.Errorf("invalid parser output: a problem needs a row counted from 1 and a detail, got row %d and detail %q", problem.Row, problem.Detail)
				}
			}
			if len(p.Meetings) == 0 && p.Skipped == 0 {
				// Nothing was kept or deliberately excluded, so the page
				// changed, not one row.
				if len(p.Problems) > 0 {
					first := p.Problems[0]
					return response{}, fmt.Errorf("%w: none of %d rows could be parsed; row %d: %s", meeting.ErrListStructureMissing, len(p.Problems), first.Row, first.Detail)
				}
				if *p.HasNext {
					return response{}, fmt.Errorf("%w: empty listing with a next page", meeting.ErrListStructureMissing)
				}
			}
			return r, nil
		}
	case "detail":
		if r.Detail != nil && r.Detail.Documents != nil && r.Listing == nil && r.Attachments == nil {
			return r, nil
		}
	case "attachments":
		if r.Attachments != nil && r.Listing == nil && r.Detail == nil {
			return r, nil
		}
	}
	return response{}, fmt.Errorf("incomplete or mismatched %s response", parser)
}
