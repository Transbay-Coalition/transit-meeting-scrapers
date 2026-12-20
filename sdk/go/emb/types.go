package emb

// Start is when a meeting begins, as the page states it.
//
// Local is the local wall time with no UTC offset: "2006-01-02" when the page
// gives only a date, "2006-01-02T15:04:05" when it gives a time, "" when the
// scraper could not read one. Label is the date text as printed. The host
// never reads a start from Label.
//
// LocalTime and LocalISO build a valid Start. A hand-written Local is
// checked when the result is encoded.
type Start struct {
	Local string
	Label string
}

// Date returns the calendar day of Local as "2006-01-02", or "" when Local is
// empty.
func (s Start) Date() string {
	if len(s.Local) < len(dateLayout) {
		return ""
	}
	return s.Local[:len(dateLayout)]
}

// Kind classifies a document. Leave it empty to let the host classify by
// label.
type Kind string

const (
	KindAgenda           Kind = "agenda"
	KindMinutes          Kind = "minutes"
	KindPriorMinutes     Kind = "prior_minutes"
	KindStaffReport      Kind = "staff_report"
	KindPresentation     Kind = "presentation"
	KindResolution       Kind = "resolution"
	KindMatterAttachment Kind = "matter_attachment"
	KindVideo            Kind = "video"
	KindOther            Kind = "other"
)

var kinds = map[Kind]bool{
	KindAgenda: true, KindMinutes: true, KindPriorMinutes: true, KindStaffReport: true,
	KindPresentation: true, KindResolution: true, KindMatterAttachment: true, KindVideo: true,
	KindOther: true,
}

// Document is one file or link published for a meeting. Key and Href are
// required. Key must stay the same when the publisher replaces the file.
// The host resolves Href against the page it appeared on.
type Document struct {
	Key         string
	Href        string
	Label       string // link text
	Title       string // attachment name
	ContentType string // only if the page states it
	External    bool   // recorded as a link, never downloaded
	Kind        Kind
	Item        string // agenda item number
	ChangeToken string // only a publisher-supplied value that changes when the file changes
}

// Video returns an external video link. An empty title means "Video".
func Video(key, href, title string) Document {
	if title == "" {
		title = "Video"
	}
	return Document{Key: key, Href: href, Label: title, Title: title, External: true, Kind: KindVideo}
}

// Meeting is what a parser reads from a listing row or a detail page.
//
// A listing row needs Title and either Detail, a same-origin link to the
// meeting's own page, or Key. A row with Detail may also set Start, Body, Key,
// Location, Cancelled, Stamp and Documents. A row without Detail is
// complete in itself and must set Documents. Such a row sets Page
// to the meeting's own page, which must show nothing the row lacks, unless
// it sets NoMeetingPage or its listing sets no_meeting_page in scraper.yaml.
//
// A detail parser must set Documents and must not set Detail, Body, Stamp,
// Page or NoMeetingPage.
//
// Documents distinguishes nil from empty. nil means the parser did not
// supply documents, which is an error wherever they are required. Use
// []Document{} for a meeting with no files.
type Meeting struct {
	Title          string
	Start          Start
	Body           string // governing body
	Detail         string
	Key            string // stable identity; required without Detail
	Documents      []Document
	Location       string
	Cancelled      bool
	SourceURL      string
	AttachmentsURL string // same-origin page listing further documents
	// Stamp is text the listing row prints that changes when the meeting's
	// page changes, such as a posted or amended date or the set of document
	// tabs. Listing rows only.
	Stamp string
	// Page is a same-origin link to the meeting's own page, on a row without
	// Detail. It claims that the page shows nothing the row lacks; the host
	// checks the claim.
	Page string
	// NoMeetingPage declares that this complete row has no page of its own.
	NoMeetingPage bool
}

// Problem is a listing row that could not be parsed. Row counts from 1 among
// the page's rows.
type Problem struct {
	Row    int
	Detail string
}

// Listing is one page of a listing. HTMLListing and CursorListing build it.
type Listing struct {
	Meetings   []Meeting // in source order
	HasNext    bool      // another page exists
	NextCursor string    // for {cursor} listings, the value for the next request
	Skipped    int       // rows recognized and deliberately excluded
	Problems   []Problem // rows that could not be parsed
}
