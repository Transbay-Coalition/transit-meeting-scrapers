package walker

import "time"

// Limits that hold for every source, whatever its configuration says. Each
// one is reported when it stops something, as an error or as a
// meeting.Problem beside the result: none cuts a result short silently.
// host/runner adds a cap on a parser's stderr, MaxStderr.
const (
	// ParserTimeout and MaxParserOutput bound one parser call. The walker
	// applies them to every Runner, so an implementation that enforces
	// neither is still bounded. Exceeding either fails the page.
	ParserTimeout   = 15 * time.Second
	MaxParserOutput = 8 << 20

	// One listing's page budget for a pass is MinListingPages, plus one page
	// per ListingDaysPerPage of the window's span, and at most
	// MaxListingPages. A walk that runs out before it reaches the end of
	// the listing or of the window fails that listing with
	// listwalk.ErrPageCap; the rows already read are kept and the pass is
	// partial.
	MinListingPages    = 5
	ListingDaysPerPage = 7
	MaxListingPages    = 200

	// MaxMeetings is the most meetings one Discover returns. The rest are
	// counted in a Problem.
	MaxMeetings = 1000

	// MaxUndatedFollowUps is the most meetings without a date, each needing
	// a follow-up page to learn one, that one Discover returns: an archive
	// that loses its dates must not turn every row into a request. The rest
	// are counted in a Problem.
	MaxUndatedFollowUps = 10

	// MaxFollowUps bounds uses of detail, attachments, audit and feed
	// pages in one pass. Cache hits also consume a use.
	MaxFollowUps = 2 * MaxMeetings

	// MaxDocuments is the most documents recorded for one meeting. The rest
	// are counted in a Problem.
	MaxDocuments = 500
)
