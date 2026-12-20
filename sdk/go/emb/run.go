package emb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

// ListingFunc reads one page of a listing.
type ListingFunc = func(*Page) (Listing, error)

// Scraper names the parser functions of one scraper. A scraper needs only
// the ones its scraper.yaml uses.
type Scraper struct {
	// Listing is the listing parser named "listing", the default.
	Listing ListingFunc
	// Listings holds listing parsers under the names scraper.yaml gives them.
	Listings map[string]ListingFunc
	// Detail reads a meeting's own page.
	Detail func(*Page) (Meeting, error)
	// Attachments reads the page a detail's AttachmentsURL points to.
	Attachments func(*Page) ([]Document, error)
}

// Page is the saved response a parser reads.
type Page struct {
	URL    string // the page's URL
	Format string // "html" or "json"

	body   []byte
	params map[string]json.RawMessage
	doc    *goquery.Document
}

// Body returns the response body, without a leading byte-order mark.
func (p *Page) Body() []byte { return p.body }

// HTML returns the root of the parsed HTML page. The page is parsed as a
// browser with JavaScript off would parse it: missing <tbody> elements are
// added and <noscript> contents are elements.
func (p *Page) HTML() *Selection {
	if p.doc == nil {
		panic(usage("Page.HTML: the page is " + p.Format + ", not html"))
	}
	return p.doc.Selection
}

// JSON decodes the page into v, as encoding/json does, except that a number
// decoded into an any is a json.Number. Field and PositiveID read those. A
// page that does not decode is a *StructureError.
func (p *Page) JSON(v any) error {
	decoder := json.NewDecoder(bytes.NewReader(p.body))
	decoder.UseNumber()
	if err := decoder.Decode(v); err != nil {
		return StructureErrorf("Expected JSON: %v", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return StructureErrorf("Expected JSON: data after the first value")
	}
	return nil
}

// HasParam reports whether the source sets the named param.
func (p *Page) HasParam(name string) bool {
	_, ok := p.params[name]
	return ok
}

// Param returns a string param from the source's "with" values. Param and
// the other Param methods stop the scraper when the param is not set or has
// another type: that is a mistake in scraper.yaml or the code, not in the
// page. Check an optional param with HasParam first.
func (p *Page) Param(name string) string { return param[string](p, name) }

// ParamInt returns an int param.
func (p *Page) ParamInt(name string) int { return param[int](p, name) }

// ParamStrings returns a string_list param.
func (p *Page) ParamStrings(name string) []string { return param[[]string](p, name) }

// ParamInts returns an int_list param.
func (p *Page) ParamInts(name string) []int { return param[[]int](p, name) }

func param[T any](p *Page, name string) T {
	var value T
	raw, ok := p.params[name]
	if !ok {
		panic(usage(fmt.Sprintf("param %q is not set; declare it in scraper.yaml", name)))
	}
	if err := json.Unmarshal(raw, &value); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		panic(usage(fmt.Sprintf("param %q is %s, not %T", name, raw, value)))
	}
	return value
}

// NewPage returns the page a parser function is given for one saved
// response: the body as fetched, the page's URL, the format ("html" or
// "json") and the source's `with` values, each a string, an int, a []string
// or a []int. It is for a scraper's own tests; Run builds the page from the
// host's request.
//
// A body that is not in the format is a *StructureError: what Run answers
// for such a page, without calling a parser.
func NewPage(body []byte, url, format string, params map[string]any) (*Page, error) {
	raw := make(map[string]json.RawMessage, len(params))
	for name, value := range params {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("param %q: %w", name, err)
		}
		raw[name] = encoded
	}
	return newPage(body, url, format, raw)
}

func newPage(body []byte, url, format string, params map[string]json.RawMessage) (*Page, error) {
	page := &Page{URL: url, Format: format, params: params}
	page.body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	var err error
	switch format {
	case "", "html":
		page.Format = "html"
		page.doc, err = parseHTML(page.body)
	case "json":
		var value any
		err = page.JSON(&value)
	default:
		err = fmt.Errorf("unsupported format %q", format)
	}
	if err != nil {
		return nil, err
	}
	return page, nil
}

// Call runs one parser function on a page and returns what Run would answer
// with, as Go values: the parser's result, or its error. It is how a test
// calls a parser that uses Must or Check, which only work under Call and Run.
//
//	list, err := emb.Call(listing, page)
//
// A *StructureError is returned, where Run would write a structure_error
// response. That covers a result that breaks a rule of the contract: a row
// with no title, a detail whose Documents is nil. Any other error is
// returned as it is, where Run would exit with a failure. A panic that is
// not from Must or Check continues.
func Call[T Listing | Meeting | []Document](parse func(*Page) (T, error), p *Page) (T, error) {
	result, err := catch(func() (T, error) { return parse(p) })
	if err == nil {
		switch v := any(result).(type) {
		case Listing:
			_, err = encodeListing(v)
		case Meeting:
			_, err = encodeDetail(v)
		case []Document:
			_, err = encodeDocuments(v)
		}
	}
	if err != nil {
		var zero T
		return zero, err
	}
	return result, nil
}

func parseHTML(body []byte) (*goquery.Document, error) {
	return parseHTMLReader(bytes.NewReader(body))
}

func parseHTMLReader(reader io.Reader) (*goquery.Document, error) {
	doc, err := goquery.NewDocumentFromReaderWithOptions(reader, html.ParseOptionEnableScripting(false))
	if err != nil {
		return nil, StructureErrorf("Expected HTML: %v", err)
	}
	return doc, nil
}

type request struct {
	RowFacts      bool                       `json:"row_facts"`
	Version       int                        `json:"version"`
	Parser        string                     `json:"parser"`
	ListingParser string                     `json:"listing_parser"`
	URL           string                     `json:"url"`
	File          string                     `json:"file"`
	Format        string                     `json:"format"`
	Params        map[string]json.RawMessage `json:"params"`
}

// Run is the whole main function of a scraper. It reads the host's request
// from standard input, calls the parser the request names, writes the
// response to standard output and exits. It does not return.
//
//   - The parser returns a *StructureError, alone or wrapped with %w, or its
//     result breaks a rule of the contract: the response is a structure_error
//     and the exit status is 0.
//   - The parser returns any other error, or panics, or the request cannot be
//     served: the message goes to standard error and the exit status is not 0.
//
// The response is the only thing written to the process's real standard
// output. Before any parser runs, Run points os.Stdout at standard error,
// and on Linux, macOS and the BSDs it also points file descriptor 1 there,
// so output from fmt.Println, from a writer created before main, from a
// direct write to descriptor 1 or from a child process all reach standard
// error. On other systems only os.Stdout is redirected.
func Run(s Scraper) {
	out := takeStdout()
	os.Exit(run(s, os.Stdin, out, os.Stderr))
}

func takeStdout() *os.File {
	out := os.Stdout
	if moved := moveStdout(); moved != nil {
		out = moved
	}
	os.Stdout = os.Stderr
	return out
}

func run(s Scraper, in io.Reader, out, diagnostics io.Writer) (status int) {
	response, err := respond(s, in)
	var data bytes.Buffer
	if err == nil {
		encoder := json.NewEncoder(&data) // ends the value with a newline
		encoder.SetEscapeHTML(false)
		err = encoder.Encode(response)
	}
	if err == nil {
		_, err = out.Write(data.Bytes())
	}
	if err != nil {
		fmt.Fprintln(diagnostics, "emb:", err)
		if _, ok := err.(*crash); ok {
			return 2
		}
		return 1
	}
	return 0
}

// crash is a panic in parser code, with the stack it happened on.
type crash struct {
	value any
	stack []byte
}

func (c *crash) Error() string {
	if message, ok := c.value.(usage); ok {
		return string(message)
	}
	return fmt.Sprintf("panic: %v\n%s", c.value, c.stack)
}

func respond(s Scraper, in io.Reader) (response wireResponse, err error) {
	defer func() {
		if r := recover(); r != nil {
			response, err = wireResponse{}, &crash{r, debug.Stack()}
		}
	}()
	response, err = answer(s, in)
	if err != nil && isStructureError(err) {
		return wireResponse{Version: 1, StructureError: messageOf(err)}, nil
	}
	return response, err
}

func answer(s Scraper, in io.Reader) (wireResponse, error) {
	response := wireResponse{Version: 1}
	var req request
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return response, fmt.Errorf("reading the request: %w", err)
	}
	if req.Version != 1 {
		return response, fmt.Errorf("unsupported request version %d", req.Version)
	}
	body, err := os.ReadFile(req.File)
	if err != nil {
		return response, fmt.Errorf("reading the page: %w", err)
	}
	page, err := newPage(body, req.URL, req.Format, req.Params)
	if err != nil {
		return response, err
	}

	switch req.Parser {
	case "listing":
		name := req.ListingParser
		if name == "" {
			name = "listing"
		}
		parse := s.Listings[name]
		if name == "listing" && s.Listing != nil {
			if parse != nil {
				return response, fmt.Errorf(`two listing parsers are named "listing"`)
			}
			parse = s.Listing
		}
		if parse == nil {
			return response, fmt.Errorf("the scraper has no listing parser named %q", name)
		}
		listing, err := catch(func() (Listing, error) { return parse(page) })
		if err != nil {
			return response, err
		}
		encoded, err := encodeListing(listing)
		if !req.RowFacts {
			for _, row := range encoded.Meetings {
				if row.Cancelled || row.Location != "" || row.NoMeetingPage {
					return response, StructureErrorf("This listing requires a walker with row_facts support")
				}
			}
		}
		response.Listing = &encoded
		return response, err
	case "detail":
		if s.Detail == nil {
			return response, fmt.Errorf("the scraper has no detail parser")
		}
		meeting, err := catch(func() (Meeting, error) { return s.Detail(page) })
		if err != nil {
			return response, err
		}
		encoded, err := encodeDetail(meeting)
		response.Detail = &encoded
		return response, err
	case "attachments":
		if s.Attachments == nil {
			return response, fmt.Errorf("the scraper has no attachments parser")
		}
		docs, err := catch(func() ([]Document, error) { return s.Attachments(page) })
		if err != nil {
			return response, err
		}
		response.Attachments, err = encodeDocuments(docs)
		return response, err
	}
	return response, fmt.Errorf("unsupported parser %q", req.Parser)
}
