package emb

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Selection is a set of HTML elements: what [Page.HTML], Find and the row
// callbacks hand a scraper. It is goquery's type under a name scrapers can use
// without importing goquery, so every goquery method works on it.
type Selection = goquery.Selection

// ParseHTML builds an HTML selection from a response body.
func ParseHTML(reader io.Reader) (*Selection, error) {
	doc, err := parseHTMLReader(reader)
	if err != nil {
		return nil, err
	}
	return doc.Selection, nil
}

// find is Selection.Find, except that an invalid selector stops the scraper.
// goquery alone treats one as matching nothing.
func find(parent *Selection, selector string) *Selection {
	matcher, err := cascadia.Compile(selector)
	if err != nil {
		panic(usage(fmt.Sprintf("invalid CSS selector %q: %v", selector, err)))
	}
	return parent.FindMatcher(matcher)
}

// Require returns the first element under parent matching the CSS selector,
// or a *StructureError when there is none.
func Require(parent *Selection, selector string) (*Selection, error) {
	found := find(parent, selector).First()
	if found.Length() == 0 {
		return nil, StructureErrorf("Missing %s", selector)
	}
	return found, nil
}

// Text returns the text of the first element under parent matching the CSS
// selector, as TextOf reads it, or "" when there is none.
func Text(parent *Selection, selector string) string {
	return TextOf(find(parent, selector).First())
}

// RequireText is Text, with a *StructureError when the element is missing or
// has no text.
func RequireText(parent *Selection, selector string) (string, error) {
	value := Text(parent, selector)
	if value == "" {
		return "", StructureErrorf("Missing text in %s", selector)
	}
	return value, nil
}

// TextOf returns the visible text of the selection: the words of every text
// node, in order, joined by single spaces. Script, style and template
// contents and comments are left out.
func TextOf(s *Selection) string {
	var words []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			words = append(words, strings.Fields(n.Data)...)
			return
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.Script || n.DataAtom == atom.Style || n.DataAtom == atom.Template) {
			return
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	for _, n := range s.Nodes {
		walk(n)
	}
	return strings.Join(words, " ")
}

// MeetingFromLink returns a listing row whose Detail is the link's href and
// whose Title is its text.
func MeetingFromLink(link *Selection) Meeting {
	return Meeting{Detail: link.AttrOr("href", ""), Title: TextOf(link)}
}

// DocumentFromLink returns a document for an <a> element: Href from href,
// Label from the link text, Title from the title attribute and ContentType
// from the type attribute. Set other fields on the result.
func DocumentFromLink(link *Selection, key string) Document {
	contentType, _, _ := strings.Cut(link.AttrOr("type", ""), ";")
	return Document{
		Key:         key,
		Href:        link.AttrOr("href", ""),
		Label:       TextOf(link),
		Title:       strings.TrimSpace(link.AttrOr("title", "")),
		ContentType: strings.TrimSpace(contentType),
	}
}

// DocumentLinks returns a document for every link under parent whose href
// matches the pattern. The key is the pattern's first capture group, or the
// whole match when it has none. The result is never nil.
//
// expectedIf, when not empty, is a CSS selector for the element that holds
// the documents: finding it with no matching link is a *StructureError.
func DocumentLinks(parent *Selection, href *regexp.Regexp, expectedIf string) ([]Document, error) {
	docs := []Document{}
	for _, link := range find(parent, "a[href]").EachIter() {
		match := href.FindStringSubmatch(link.AttrOr("href", ""))
		if match == nil {
			continue
		}
		docs = append(docs, DocumentFromLink(link, match[min(1, len(match)-1)]))
	}
	if len(docs) == 0 && expectedIf != "" && find(parent, expectedIf).Length() > 0 {
		return nil, StructureErrorf("Found %s but no links matching %s", expectedIf, href)
	}
	return docs, nil
}

// PDFLinks returns each link to a PDF inside the elements matching the
// sections selector, once per href, in source order. No matching section is
// a *StructureError. The result is never nil.
func PDFLinks(page *Selection, sections string) ([]*Selection, error) {
	containers := find(page, sections)
	if containers.Length() == 0 {
		return nil, StructureErrorf("Missing %s", sections)
	}
	links := []*Selection{}
	seen := map[string]bool{}
	for _, link := range find(containers, "a[href]").EachIter() {
		href := link.AttrOr("href", "")
		if !seen[href] && strings.HasSuffix(strings.ToLower(Filename(href)), ".pdf") {
			seen[href] = true
			links = append(links, link)
		}
	}
	return links, nil
}

// Rows says how HTMLListing finds a listing's rows. Select, Empty and Next
// are CSS selectors matched under the parent passed to HTMLListing.
type Rows struct {
	Select string // every row; required
	Empty  string // present when the page legitimately has no rows
	Next   string // present when another page exists
	// Cursor is for a listing whose URL has {cursor}. It is called with the
	// first element matching Next and returns the value for the next
	// request, usually read from that link's href. A blank value is a
	// *StructureError. Leave it nil for a listing that pages by {page} or
	// has one page.
	Cursor func(next *Selection) (string, error)
}

// HTMLListing reads one page of an HTML listing. It calls parse for each
// element matching rows.Select, in order.
//
//   - parse returns a Meeting: the row is kept.
//   - parse returns SkipRow: the row is counted in Skipped.
//   - parse returns a *StructureError, or a Meeting that is not a valid
//     listing row: the row becomes a Problem and the other rows are kept.
//   - parse returns any other error: HTMLListing returns it.
//
// The page is a *StructureError when no row matches and rows.Empty does not
// match either, or when no row was kept or skipped and at least one failed.
//
// HasNext is whether rows.Next matches. With rows.Cursor set, NextCursor is
// what it returns for that element.
func HTMLListing(parent *Selection, rows Rows, parse func(row *Selection) (Meeting, error)) (Listing, error) {
	if rows.Select == "" {
		panic(usage("emb.HTMLListing: Rows.Select is required"))
	}
	if rows.Cursor != nil && rows.Next == "" {
		panic(usage("emb.HTMLListing: Rows.Cursor needs Rows.Next"))
	}
	matched := find(parent, rows.Select)
	var out Listing
	for i, row := range matched.EachIter() {
		if err := out.add(i+1, func() (Meeting, error) { return parse(row) }); err != nil {
			return Listing{}, fmt.Errorf("%s row %d: %w", rows.Select, i+1, err)
		}
	}
	if matched.Length() == 0 && (rows.Empty == "" || find(parent, rows.Empty).Length() == 0) {
		return Listing{}, StructureErrorf("No rows matching %s and no empty state", rows.Select)
	}
	if err := out.unreadable(rows.Select); err != nil {
		return Listing{}, err
	}
	if rows.Next == "" {
		return out, nil
	}
	next := find(parent, rows.Next).First()
	out.HasNext = next.Length() > 0
	if out.HasNext && rows.Cursor != nil {
		cursor, err := catch(func() (string, error) { return rows.Cursor(next) })
		if err != nil {
			return Listing{}, err
		}
		if strings.TrimSpace(cursor) == "" {
			return Listing{}, StructureErrorf("Missing next cursor in %s", rows.Next)
		}
		out.NextCursor = cursor
	}
	return out, nil
}

// add files one row's outcome. It returns only errors that fail the page.
func (l *Listing) add(n int, parse func() (Meeting, error)) error {
	meeting, err := catch(parse)
	if err == nil {
		_, err = encodeRow(meeting)
	}
	switch {
	case err == nil:
		l.Meetings = append(l.Meetings, meeting)
	case errors.Is(err, SkipRow):
		l.Skipped++
	case isStructureError(err):
		l.Problems = append(l.Problems, Problem{Row: n, Detail: messageOf(err)})
	default:
		return err
	}
	return nil
}

// unreadable reports a page on which no row was kept or skipped and some
// failed: the page's structure changed, not one row.
func (l *Listing) unreadable(what string) error {
	if len(l.Meetings) > 0 || l.Skipped > 0 || len(l.Problems) == 0 {
		return nil
	}
	first := l.Problems[0]
	return StructureErrorf("%s: none of %d rows could be parsed; row %d: %s", what, len(l.Problems), first.Row, first.Detail)
}
