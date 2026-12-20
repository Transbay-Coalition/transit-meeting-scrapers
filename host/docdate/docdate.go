// Package docdate derives, from a document's own title and URL, the date of the
// meeting it records — the question "whose minutes are these?".
//
// It exists because most agencies here publish meeting N's minutes as a
// consent-calendar item on meeting N+1's agenda, so the meeting a minutes
// document hangs off is not the meeting it is about.
// Every affected site carries the answer somewhere in the link text or the
// filename, in one of a handful of formats, so the extraction is shared even
// though the decision to trust it stays with each caller.
//
// The governing rule is that a wrong date is worse than no date. A caller
// that gets nothing back still types the document meeting.KindPriorMinutes,
// which is true and already stops the corruption; a caller handed the wrong
// date files real minutes under the wrong meeting and nothing downstream can
// tell.
// So every rule below fails closed, and CoveredDate reports false rather than
// choose between two readings.
package docdate

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxLookback bounds how far before the publishing meeting a covered date named
// WITH a year may sit. Consent-calendar minutes are the immediately preceding
// meeting's, so even an annual body clears this comfortably; the bound is here
// to reject a stray number that happens to parse as a date. Failing it costs
// only the refinement — the document is still typed as another meeting's
// minutes.
const maxLookback = 2 * 365 * 24 * time.Hour

// maxYearlessLookback is the same bound for a candidate that named a month and
// day but no year, and it is far tighter because the failure mode is different.
//
// A year-less date is resolved to its latest occurrence before publishedOn. When
// the month/day falls on or after publishedOn that occurrence is exactly twelve
// months earlier — the same month and day, one year back. For any body that
// meets on a fixed day of the month that lands on a REAL past meeting, so the
// wrong answer is indistinguishable from a right one and nothing downstream ever
// questions it. That is the worst outcome this package can produce.
//
// The rule the year-less path exists for is December minutes appearing on a
// January agenda: roughly one meeting interval back. 200 days clears a quarterly
// body's ~92-day interval and a body that skips a summer (~150 days), while
// sitting 165 days below the 365-day wrap, so no wrap can ever satisfy it.
const maxYearlessLookback = 200 * 24 * time.Hour

// Civil reduces an instant to the calendar date it fell on in loc, as a UTC
// midnight.
//
// Callers must pass CoveredDate a civil date, not a raw StartUTC, and this is
// how. A meeting at 5:30pm Pacific has a StartUTC on the FOLLOWING calendar day,
// so a document named for the meeting's own date would not be recognised as
// naming it — the "drop the publishing meeting's own date" rule below would
// silently stop working, for every evening-meeting body at once.
func Civil(t time.Time, loc *time.Location) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Every numeric pattern below is matched WITHOUT a boundary group and its
// neighbouring bytes are then checked by index. Spelling the boundary as
// (?:[^0-9]|$) consumes the separator, which hides a second date one character
// away — "5.20.2026-6.17.2026" reads as one date, and the ambiguity rule that
// should have declined never sees the conflict.
//
// Three components are required of every numeric form, and the two-digit-year
// form refuses '.' as a separator. Both rules exist because item numbers look
// like dates in this corpus. Two-component forms are item numbers: alamedactc
// names a document "6.1_COMM_Minutes_20260625.pdf" and sfmta labels items
// "10.1". Dotted labels also nest ("\d+(\.\d+)*" in alamedactc), so a dotted
// three-component like "10.1.25" is an item number a dotted M.D.YY pattern
// would read as 2025-10-01. Dotted separators stay valid with a FOUR-digit
// year ("5.20.2026", viewpublisher), which no item label can produce.
var (
	// 2026-05-05 — sfmta board filenames.
	reISO = regexp.MustCompile(`(\d{4})-(\d{1,2})-(\d{1,2})`)
	// 2025-1120 — goldengate asset filenames, and ONLY those: this shape has no
	// separator between month and day, so it also reads a four-digit sequence
	// number ("Resolution 2026-0123") as a date. It is accepted only at the
	// start of a URL path segment, where goldengate puts it, and never in a
	// title.
	reYearMMDD = regexp.MustCompile(`^(\d{4})-(\d{2})(\d{2})`)
	// 20260625 — alamedactc MetaViewer filenames. The anchor text IS the
	// uploaded filename, so this must work on titles too; what keeps it from
	// reading any 8-digit id as a date is fileBounded, which demands filename
	// punctuation on both sides rather than the whitespace of prose.
	reCompact = regexp.MustCompile(`(\d{4})(\d{2})(\d{2})`)
	// 5.20.2026 / 6-4-2026 — viewpublisher link text.
	reMDYYYY = regexp.MustCompile(`(\d{1,2})[./-](\d{1,2})[./-](\d{4})`)
	// 6-4-26 — sfmta CAC filenames. Board and CAC do not share a format. No
	// '.' separator: a dotted three-component is an item number, see above.
	reMDYY = regexp.MustCompile(`(\d{1,2})[/-](\d{1,2})[/-](\d{2})`)
	// "June 23", "June 23, 2026" — sfcta filenames and item text. Only the full
	// name and its standard abbreviation are accepted, as whole words: a
	// month-prefix pattern read "Marin", "Market", "Marina", "Novato",
	// "Junction", "Mayor" and "Decision" as months, and the first three are
	// pervasive in a Bay Area corpus. The day is not followed by a word
	// boundary: sfcta writes "June 23Minutes".
	reMonthDay = regexp.MustCompile(`(?i)(january|jan|february|feb|march|mar|april|apr|may|june|jun|july|jul|august|aug|september|sept|sep|october|oct|november|nov|december|dec)\.?\s*(\d{1,2})`)
)

var monthByName = map[string]time.Month{
	"january": time.January, "jan": time.January,
	"february": time.February, "feb": time.February,
	"march": time.March, "mar": time.March,
	"april": time.April, "apr": time.April,
	"may":  time.May,
	"june": time.June, "jun": time.June,
	"july": time.July, "jul": time.July,
	"august": time.August, "aug": time.August,
	"september": time.September, "sept": time.September, "sep": time.September,
	"october": time.October, "oct": time.October,
	"november": time.November, "nov": time.November,
	"december": time.December, "dec": time.December,
}

// candidate is one parsed date. year==0 means the source named a month and day
// but no year, which is resolved against the publishing date later.
type candidate struct {
	year  int
	month time.Month
	day   int
}

// CoveredDate reports the meeting date that title and u say this document
// records, given the civil date of the meeting it was published on.
//
// It returns false unless exactly one distinct date survives, because the
// alternatives are all worse than declining. The rules, in order:
//
//   - title and the FINAL path segment of u are scanned SEPARATELY and their
//     results merged. Scanning them as one joined string lets a month in the
//     title pair with a day in the URL, synthesizing a date that appears in
//     neither.
//   - Directory components of u are not scanned. They are numbers about the
//     site, not the document: goldengate serves every file from paths like
//     /assets/1/25/, which a month/day pattern reads as a date on every
//     document it has.
//   - A date equal to publishedOn is dropped rather than returned. SFMTA
//     prefixes every document with the meeting's own date, so this is the rule
//     that separates "names another meeting" from "names this one". Use
//     NamesPublishedDate to tell that case from "named no date at all".
//   - A date on or after publishedOn is refused outright. Minutes cannot record
//     a meeting that has not happened.
//   - A year-less date resolves to its latest occurrence strictly before
//     publishedOn, and only within maxYearlessLookback of it.
//   - Anything older than maxLookback is refused as junk.
//   - A string that names a year in a shape the patterns do not read refuses
//     outright rather than falling through to the year-less rule, which would
//     substitute a year the document does not claim.
//
// publishedOn must be a civil date — see Civil.
func CoveredDate(title, u string, publishedOn time.Time) (time.Time, bool) {
	if publishedOn.IsZero() {
		return time.Time{}, false
	}
	pub := midnightUTC(publishedOn)

	cands, ok := scan(title, u)
	if !ok {
		return time.Time{}, false
	}

	seen := map[time.Time]bool{}
	for _, c := range cands {
		d, ok := resolve(c, pub)
		if !ok {
			continue
		}
		seen[d] = true
	}
	if len(seen) != 1 {
		return time.Time{}, false
	}
	for d := range seen {
		return d, true
	}
	return time.Time{}, false
}

// NamesPublishedDate reports whether title or u names the publishing meeting's
// OWN date and names no earlier date that could be a covered meeting.
//
// CoveredDate returns the same false for three outcomes: no date named, only
// the publishing meeting's own date named, and two or more earlier dates
// surviving (the ambiguity decline). A caller promoting a document to "this
// meeting's own record" needs the second told apart from ALL of them, not just
// the first: a title naming this meeting's date beside earlier meetings' is
// naming other meetings' minutes, and promoting on it files those under this
// meeting. So any candidate that resolves to a date strictly before
// publishedOn — one earlier date or several — returns false, and only a string
// whose sole resolvable claim is the publishing date returns true.
//
// Only a candidate with an EXPLICIT year counts as naming the publishing date.
// A year-less "May 19" on a May 19 meeting is one twelve-month wrap away from
// a different real meeting, and the cost of being wrong here is a document
// typed as this meeting's own minutes when the meeting has none — the
// corruption this package exists to prevent.
//
// publishedOn must be a civil date — see Civil.
func NamesPublishedDate(title, u string, publishedOn time.Time) bool {
	if publishedOn.IsZero() {
		return false
	}
	pub := midnightUTC(publishedOn)

	cands, ok := scan(title, u)
	if !ok {
		return false
	}
	names := false
	for _, c := range cands {
		// An earlier date a covered meeting could own vetoes the answer,
		// whatever else the string names. resolve is the same test CoveredDate
		// applies, so the two cannot disagree about what counts as one.
		if _, ok := resolve(c, pub); ok {
			return false
		}
		if c.year == 0 {
			continue
		}
		if d, ok := civil(c.year, c.month, c.day); ok && d.Equal(pub) {
			names = true
		}
	}
	return names
}

func midnightUTC(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// scan collects every date candidate title and u name. ok is false when either
// string names a year in a shape the patterns cannot read — see trailingYear.
func scan(title, u string) (cands []candidate, ok bool) {
	fromTitle, ok := parseText(title, false)
	if !ok {
		return nil, false
	}
	fromURL, ok := parseText(lastPathSegment(u), true)
	if !ok {
		return nil, false
	}
	return append(fromTitle, fromURL...), true
}

// parseText extracts every candidate from one string. isSegment marks the string
// as a URL's final path segment, which unlocks the goldengate year-MMDD form;
// that form is too loose to run against prose.
func parseText(text string, isSegment bool) ([]candidate, bool) {
	if text == "" {
		return nil, true
	}
	var out []candidate

	for _, loc := range reISO.FindAllStringSubmatchIndex(text, -1) {
		if !digitBounded(text, loc[0], loc[1]) {
			continue
		}
		out = append(out, candidate{year: num(text, loc, 1), month: time.Month(num(text, loc, 2)), day: num(text, loc, 3)})
	}
	if isSegment {
		if loc := reYearMMDD.FindStringSubmatchIndex(text); loc != nil && digitBounded(text, loc[0], loc[1]) {
			out = append(out, candidate{year: num(text, loc, 1), month: time.Month(num(text, loc, 2)), day: num(text, loc, 3)})
		}
	}
	for _, loc := range reCompact.FindAllStringSubmatchIndex(text, -1) {
		if !fileBounded(text, loc[0], loc[1]) {
			continue
		}
		out = append(out, candidate{year: num(text, loc, 1), month: time.Month(num(text, loc, 2)), day: num(text, loc, 3)})
	}
	for _, loc := range reMDYYYY.FindAllStringSubmatchIndex(text, -1) {
		if !digitBounded(text, loc[0], loc[1]) {
			continue
		}
		out = append(out, candidate{year: num(text, loc, 3), month: time.Month(num(text, loc, 1)), day: num(text, loc, 2)})
	}
	for _, loc := range reMDYY.FindAllStringSubmatchIndex(text, -1) {
		if !digitBounded(text, loc[0], loc[1]) {
			continue
		}
		// Two-digit years are this century. A 20th-century minutes document is
		// not something this corpus reaches, and maxLookback rejects one anyway.
		out = append(out, candidate{year: 2000 + num(text, loc, 3), month: time.Month(num(text, loc, 1)), day: num(text, loc, 2)})
	}
	for _, loc := range reMonthDay.FindAllStringSubmatchIndex(text, -1) {
		// A letter in front means the match is inside a longer word; '_' and
		// digits in front do not, because sfcta writes "Item2_June 23Minutes".
		if loc[0] > 0 && isLetter(text[loc[0]-1]) {
			continue
		}
		// A digit after means the day is the head of a longer number: "June
		// 2026" is a month and a year, not June the 20th.
		if loc[1] < len(text) && isDigit(text[loc[1]]) {
			continue
		}
		mo, ok := monthByName[strings.ToLower(text[loc[2]:loc[3]])]
		if !ok {
			continue
		}
		year, ok := trailingYear(text[loc[1]:])
		if !ok {
			return nil, false
		}
		out = append(out, candidate{year: year, month: mo, day: num(text, loc, 2)})
	}
	return out, true
}

// trailingYear reads what follows a "June 3" head: an optional ordinal suffix,
// any number of continuation days ("-5" of a range, " and 4" of a list), then
// the year. It returns 0 when the text names no year.
//
// ok is false when a four-digit number sits in the year position in a shape this
// does not read. Declining there is the whole point: an uncaptured year does not
// leave the candidate year-less in the harmless sense, it hands it to the
// year-less rule, which substitutes the latest occurrence before publishedOn and
// silently rewrites "the June 3rd, 2025 Meeting" into 2026.
func trailingYear(tail string) (int, bool) {
	i := skipOrdinal(tail, 0)
	for {
		j := skipContinuation(tail, i)
		if j == i {
			break
		}
		i = j
	}

	i = skipYearSeparators(tail, i)
	if i < len(tail) && isDigit(tail[i]) {
		j := endOfDigits(tail, i)
		if j-i == 4 {
			return atoi(tail[i:j]), true
		}
		return 0, false // a number where the year goes, but not a year
	}

	// No year in the year position. A four-digit run still reachable across
	// nothing but punctuation is a year written in a shape this cannot read;
	// refuse rather than fall through to the year-less rule. Stopping at the
	// first letter is what keeps "June 23Minutes_2026-07-14.pdf" readable — the
	// 2026 there belongs to a separate ISO date, not to "June 23".
	j := i
	for j < len(tail) && !isDigit(tail[j]) && !isLetter(tail[j]) {
		j++
	}
	if j > i && j < len(tail) && isDigit(tail[j]) && endOfDigits(tail, j)-j == 4 {
		return 0, false
	}
	return 0, true
}

// skipOrdinal consumes an "st"/"nd"/"rd"/"th" suffix on a day number. A longer
// word starting with those two letters is not one.
func skipOrdinal(s string, i int) int {
	if i+2 > len(s) {
		return i
	}
	switch strings.ToLower(s[i : i+2]) {
	case "st", "nd", "rd", "th":
		if i+2 == len(s) || !isLetter(s[i+2]) {
			return i + 2
		}
	}
	return i
}

// skipContinuation consumes one further day of a range or list — the "-5" of
// "June 3-5, 2025", the " and 4" of "June 3 and 4, 2025" — so the year that
// follows one is still found. It returns i unchanged when there is none, and
// refuses to treat a run of more than two digits as a day, which is what stops
// it eating the year out of "June 3, 2025".
func skipContinuation(s string, i int) int {
	j := skipSpace(s, i)
	switch {
	case j < len(s) && (s[j] == '-' || s[j] == ',' || s[j] == '&'):
		j++
	case strings.HasPrefix(s[j:], "–"), strings.HasPrefix(s[j:], "—"):
		j += len("–") // en and em dash are both three bytes
	case hasWord(s[j:], "and"):
		j += len("and")
	default:
		return i
	}
	j = skipSpace(s, j)
	if hasWord(s[j:], "and") { // ", and 4"
		j = skipSpace(s, j+len("and"))
	}
	k := endOfDigits(s, j)
	if k == j || k-j > 2 {
		return i
	}
	return skipOrdinal(s, k)
}

// skipYearSeparators steps over what may stand between a day and its year:
// spaces, a comma, and the word "of".
func skipYearSeparators(s string, i int) int {
	for {
		for i < len(s) && (isSpace(s[i]) || s[i] == ',') {
			i++
		}
		if !hasWord(s[i:], "of") {
			return i
		}
		i += len("of")
	}
}

// resolve turns a candidate into a real date and applies the ordering rules.
// Every rejection here is deliberate: the caller reads false as "we could not
// tell", which is a safe answer, so a doubtful candidate must not survive.
func resolve(c candidate, pub time.Time) (time.Time, bool) {
	if c.month < time.January || c.month > time.December || c.day < 1 || c.day > 31 {
		return time.Time{}, false
	}

	if c.year == 0 {
		// Year-less: the latest occurrence strictly before the publishing date.
		// Two steps is enough — the same month/day in the publishing year, or in
		// the year before. The test is Before(pub), not "skip the publishing
		// year": a month/day equal to pub's own is not an earlier meeting.
		for _, y := range []int{pub.Year(), pub.Year() - 1} {
			d, ok := civil(y, c.month, c.day)
			if !ok || !d.Before(pub) {
				continue
			}
			if pub.Sub(d) > maxYearlessLookback {
				return time.Time{}, false
			}
			return d, true
		}
		return time.Time{}, false
	}

	d, ok := civil(c.year, c.month, c.day)
	if !ok {
		return time.Time{}, false
	}
	if !d.Before(pub) {
		return time.Time{}, false
	}
	if pub.Sub(d) > maxLookback {
		return time.Time{}, false
	}
	return d, true
}

// civil builds a date and rejects one that does not exist. time.Date normalizes
// out of range values — February 30 becomes March 2 — so the round trip is what
// tells a real date from a misparse.
func civil(y int, m time.Month, d int) (time.Time, bool) {
	if y < 1900 || y > 2200 {
		return time.Time{}, false
	}
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || t.Month() != m || t.Day() != d {
		return time.Time{}, false
	}
	return t, true
}

// lastPathSegment is the filename part of u, percent-decoded once, with any
// query string dropped. A bare string that is not a URL is treated as a path,
// which is what makes this usable on a stored URL of either shape.
//
// A trailing slash yields "", not the directory in front of it: ".../2026-06-03/"
// and ".../2026-06-03/download" must not disagree about whether a date was
// named, and "no filename" is the fail-closed reading of both.
func lastPathSegment(u string) string {
	if u == "" {
		return ""
	}
	p := u
	decoded := false
	if parsed, err := url.Parse(u); err == nil && parsed.Path != "" {
		// url.Parse decodes Path already; a second PathUnescape here would
		// decode "%2520" twice.
		p = parsed.Path
		decoded = true
	} else if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if !decoded {
		if dec, err := url.PathUnescape(p); err == nil {
			p = dec
		}
	}
	return p
}

// digitBounded reports whether text[lo:hi] is not part of a longer number. The
// guard bytes are read by index rather than matched, so they stay available to
// the next match.
func digitBounded(text string, lo, hi int) bool {
	if lo > 0 && isDigit(text[lo-1]) {
		return false
	}
	return hi >= len(text) || !isDigit(text[hi])
}

// fileBounded reports whether text[lo:hi] is delimited the way a filename
// delimits a date stamp. An eight-digit run separated by spaces is prose, where
// it is far likelier to be an id than a date ("Minutes 20260625"); one separated
// by '_', '-', '.' or the ends of the string is the alamedactc convention
// ("6.1_COMM_Minutes_20260625.pdf").
func fileBounded(text string, lo, hi int) bool {
	sep := func(b byte) bool {
		switch b {
		case '_', '-', '.', '/', '(', ')':
			return true
		}
		return false
	}
	if lo > 0 && !sep(text[lo-1]) {
		return false
	}
	return hi >= len(text) || sep(text[hi])
}

func num(text string, loc []int, group int) int {
	lo, hi := loc[2*group], loc[2*group+1]
	if lo < 0 {
		return 0
	}
	return atoi(text[lo:hi])
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isLetter(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

func skipSpace(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return i
}

func endOfDigits(s string, i int) int {
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}

// hasWord reports whether s starts with word (case-insensitively) as a whole
// word: "and 4" does, "Andrew 4" does not.
func hasWord(s, word string) bool {
	if len(s) < len(word) || !strings.EqualFold(s[:len(word)], word) {
		return false
	}
	return len(s) == len(word) || !isLetter(s[len(word)])
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
