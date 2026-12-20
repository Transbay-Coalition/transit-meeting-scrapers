package docdate

import (
	"testing"
	"time"
)

func d(y int, m time.Month, day int) time.Time {
	return time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
}

// TestCoveredDate works from real strings. Every case in the first group is a
// title or URL observed on a public agency site, so a change that breaks one
// is a change that breaks a live source.
func TestCoveredDate(t *testing.T) {
	cases := []struct {
		name      string
		title     string
		url       string
		published time.Time
		want      time.Time
		wantOK    bool
	}{
		// sfmta board: the filename is the anchor's title attribute.
		{
			name:      "sfmta board ISO filename",
			title:     "2026-05-05 MTAB Minutes.pdf",
			published: d(2026, time.May, 19),
			want:      d(2026, time.May, 5),
			wantOK:    true,
		},
		// The 2026-03-17 page carries two, which is why coverage is per
		// document and not a column on the meeting.
		{
			name:      "sfmta special meeting minutes",
			title:     "2026-02-03 MTAB Minutes - Special Meeting.pdf",
			published: d(2026, time.March, 17),
			want:      d(2026, time.February, 3),
			wantOK:    true,
		},
		{
			name:      "sfmta regular minutes on the same page",
			title:     "2026-03-03 MTAB Minutes.pdf",
			published: d(2026, time.March, 17),
			want:      d(2026, time.March, 3),
			wantOK:    true,
		},
		// sfmta CAC does NOT use the board's format. The
		// filename hypothesis sampled board pages only.
		{
			name:      "sfmta CAC two-digit year",
			title:     "6-4-26 CAC Minutes.pdf",
			published: d(2026, time.July, 2),
			want:      d(2026, time.June, 4),
			wantOK:    true,
		},
		{
			name:      "sfmta CAC across the new year",
			title:     "12-4-25 CAC Minutes_0.pdf",
			published: d(2026, time.January, 8),
			want:      d(2025, time.December, 4),
			wantOK:    true,
		},
		// viewpublisher / SMART: the date is in the anchor text, and the
		// leading "02" is an item number that must not be read as a date.
		{
			name:      "smart item-numbered draft minutes",
			title:     "02 06.17.2026 Draft Minutes",
			published: d(2026, time.July, 15),
			want:      d(2026, time.June, 17),
			wantOK:    true,
		},
		{
			name:      "smart draft minutes trailing date",
			title:     "Draft Minutes 5.20.2026",
			published: d(2026, time.June, 17),
			want:      d(2026, time.May, 20),
			wantOK:    true,
		},
		// alamedactc: "6.1" is a consent item number, "20260625" is the date.
		{
			name:      "alamedactc compact date with item prefix",
			title:     "6.1_COMM_Minutes_20260625.pdf",
			published: d(2026, time.July, 23),
			want:      d(2026, time.June, 25),
			wantOK:    true,
		},
		// sfcta: the filename carries BOTH the covered meeting (year-less)
		// and the node's own date. Dropping the publishing date is what
		// leaves exactly one survivor.
		{
			name:      "sfcta two dates, one of them the node's own",
			title:     "Item2_June 23Minutes",
			url:       "https://www.sfcta.org/sites/default/files/2026-07/SFCTA_Board_Item2_June%2023Minutes_2026-07-14.pdf",
			published: d(2026, time.July, 14),
			want:      d(2026, time.June, 23),
			wantOK:    true,
		},
		{
			name:      "sfcta item text with explicit year",
			title:     "Approve the Minutes of the June 23, 2026 Meeting - ACTION*",
			published: d(2026, time.July, 14),
			want:      d(2026, time.June, 23),
			wantOK:    true,
		},
		{
			name:      "sfcta em-dash TIMMA variant",
			title:     "Approve the Minutes of the April 28, 2026 Meeting — ACTION*",
			published: d(2026, time.June, 23),
			want:      d(2026, time.April, 28),
			wantOK:    true,
		},

		// --- must NOT produce a date ---

		// goldengate names its minutes for the meeting's own date, so there
		// is nothing to re-attribute and it must keep KindMinutes.
		{
			name:      "goldengate filename date equals the meeting",
			url:       "/assets/1/25/2026-0226-bocomm-minutes-signed.pdf?13970",
			published: d(2026, time.February, 26),
			wantOK:    false,
		},
		// The directory components /assets/1/25/ are the trap this rule exists
		// for: a lenient month/day pattern reads them as a date on every file.
		{
			name:      "goldengate asset path components are not dates",
			title:     "Minutes",
			url:       "/assets/1/25/some-minutes-signed.pdf?13970",
			published: d(2026, time.February, 26),
			wantOK:    false,
		},
		{
			name:      "sfmta agenda names its own meeting",
			title:     "2026-07-21 MTAB Agenda.pdf",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "no date at all",
			title:     "Minutes PDF",
			url:       "/media/45051/download?inline",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "a future date is refused, not returned",
			title:     "2026-08-15 MTAB Minutes.pdf",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "two different dates is ambiguous",
			title:     "Minutes of 5.20.2026 and 6.17.2026",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "older than the lookback bound is junk",
			title:     "1999-12-31 Minutes.pdf",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "item numbers are not month/day",
			title:     "10.1 Minutes discussion",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "a bare media id is not a date",
			title:     "Item 45051 Minutes",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "February 30 does not exist",
			title:     "2026-02-30 Minutes.pdf",
			published: d(2026, time.July, 21),
			wantOK:    false,
		},
		{
			name:      "zero published date declines rather than guessing",
			title:     "2026-05-05 MTAB Minutes.pdf",
			published: time.Time{},
			wantOK:    false,
		},

		// The year-less wrap. Read literally, "December 10" on a January
		// agenda would resolve into the coming December — a meeting that has
		// not happened. It must land in the year just ended.
		{
			name:      "year-less December on a January agenda",
			title:     "Item 2 December 10 Minutes",
			published: d(2027, time.January, 13),
			want:      d(2026, time.December, 10),
			wantOK:    true,
		},
		{
			name:      "year-less same-year month",
			title:     "Item2_June 23Minutes",
			published: d(2026, time.July, 14),
			want:      d(2026, time.June, 23),
			wantOK:    true,
		},
	}

	runCoveredDateCases(t, cases)
}

// TestCoveredDateWrongDates is one group per class of WRONG date the derivation
// used to return. A wrong date files real minutes under the wrong meeting and
// nothing downstream can tell, so each of these is worth a refusal.
func TestCoveredDateWrongDates(t *testing.T) {
	cases := []struct {
		name      string
		title     string
		url       string
		published time.Time
		want      time.Time
		wantOK    bool
	}{
		// --- an explicit year must never be discarded and re-guessed ---
		//
		// The year group only matched a year immediately after the day, so an
		// ordinal, a day range or an "and"-joined day dropped it, and the
		// year-less rule then substituted the latest occurrence before
		// publishedOn — 2026 for a document that says 2025.
		{
			name:      "ordinal day with a comma before the year",
			title:     "Approve the Minutes of the June 3rd, 2025 Meeting",
			published: d(2026, time.July, 15),
			want:      d(2025, time.June, 3),
			wantOK:    true,
		},
		{
			// sfmta serves this live: its CAC past-meetings list links
			// /calendar/citizens-advisory-council-cac-regular-meeting-april-3rd-2025.
			name:      "ordinal day, no comma",
			title:     "Citizens Advisory Council (CAC) regular meeting - April 3rd 2025",
			published: d(2026, time.July, 15),
			want:      d(2025, time.April, 3),
			wantOK:    true,
		},
		{
			name:      "day range keeps its year",
			title:     "Minutes of June 3-5, 2025 retreat",
			published: d(2026, time.July, 15),
			want:      d(2025, time.June, 3),
			wantOK:    true,
		},
		{
			name:      "and-joined days keep their year",
			title:     "Minutes of June 3 and 4, 2025",
			published: d(2026, time.July, 15),
			want:      d(2025, time.June, 3),
			wantOK:    true,
		},
		{
			// Reading the year is what makes this too old to accept. Discarding
			// it produced 2026-05-22 — inside the bound, and wrong.
			name:      "ordinal day older than the lookback bound",
			title:     "Minutes of the May 22nd, 2024 Meeting",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// A year in a shape the patterns do not read must refuse, not fall
			// through to the year-less rule.
			name:      "unreadable year position declines",
			title:     "Minutes of the June 3 (2025) session",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},

		// --- the two-component numeric forms ---
		//
		// "{YYYY}-{MMDD}" exists for goldengate asset filenames and nothing else.
		// Applied to prose it reads a sequence number as a date.
		{
			name:      "resolution number is not a date",
			title:     "Resolution 2026-0123 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "contract number is not a date",
			title:     "Contract 2025-0630 minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "ordinance number is not a date",
			title:     "Ordinance No. 2026-0201 minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// The one shape the form exists for still works.
			name:      "goldengate year-MMDD filename",
			title:     "Minutes",
			url:       "https://www.goldengate.org/assets/1/25/2025-1120-bocomm-minutes-signed.pdf?13610",
			published: d(2026, time.July, 15),
			want:      d(2025, time.November, 20),
			wantOK:    true,
		},
		{
			// Same digits, in a title rather than a path segment.
			name:      "year-MMDD in a title is not read",
			title:     "2025-1120 minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},

		// --- the compact form is a filename convention ---
		{
			name:      "eight digits in prose are not a date",
			title:     "Minutes 20260625",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// The alamedactc anchor text IS the uploaded filename, and it must
			// keep working: '_' and '.' delimit the stamp.
			name:      "alamedactc filename-delimited compact date",
			title:     "6.1_COMM_Minutes_20260625.pdf",
			published: d(2026, time.July, 15),
			want:      d(2026, time.June, 25),
			wantOK:    true,
		},

		// --- dotted three-component numbers are item numbers, not dates ---
		//
		// alamedactc's item labels are multi-level ("\d+(\.\d+)*"), so "10.1.25"
		// is a label a dotted M.D.YY pattern reads as 2025-10-01. The
		// two-digit-year numeric form therefore refuses '.'; sfmta CAC, its only
		// live consumer, writes hyphens. A dotted FOUR-digit year stays a date.
		{
			name:      "dotted multi-level item number is not a date",
			title:     "10.1.25 Minutes discussion",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "dotted section number is not a date",
			title:     "Section 8.1.25 Amendment Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "dotted attachment number is not a date",
			title:     "Minutes Attachment 1.2.25",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "hyphenated two-digit year still parses",
			title:     "6-4-26 CAC Minutes",
			published: d(2026, time.July, 2),
			want:      d(2026, time.June, 4),
			wantOK:    true,
		},
		{
			name:      "dotted four-digit year still parses",
			title:     "Draft Minutes 5.20.2026",
			published: d(2026, time.June, 17),
			want:      d(2026, time.May, 20),
			wantOK:    true,
		},

		// --- a month PREFIX is not a month ---
		//
		// "Marin", "Market" and "Novato" are pervasive in a Bay Area corpus, and
		// a (jan|feb|...)[a-z]* pattern read every one of them as a month.
		{
			name:      "Marin is not March",
			title:     "Marin 3 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Marina is not March",
			title:     "Marina 15 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Market is not March",
			title:     "Market 10 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Novato is not November",
			title:     "Novato 12 minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Junction is not June",
			title:     "Junction 5 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Mayor is not May",
			title:     "Mayor 3 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Decision is not December",
			title:     "Decision 12 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "Augment is not August",
			title:     "Augment 3 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// Real Marin Transit item text, from a Granicus ViewPublisher
			// agenda page.
			name:      "Marin item text with a fiscal year",
			title:     "Marin County Transit District Third Quarter FY 2025/26 Financial Report",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// The same fixture's consent item, which does name a date.
			name:      "Marin consent item names a real date",
			title:     "a. Minutes for May 4, 2026 Board Meeting",
			published: d(2026, time.June, 1),
			want:      d(2026, time.May, 4),
			wantOK:    true,
		},
		{
			name:      "abbreviations still parse",
			title:     "Draft Minutes, Sept. 3, 2025",
			published: d(2026, time.July, 15),
			want:      d(2025, time.September, 3),
			wantOK:    true,
		},

		// --- the twelve-month wrap ---
		//
		// A year-less month/day on or after publishedOn used to resolve exactly
		// one year back. For any body meeting on a fixed day of the month that
		// lands on a REAL earlier meeting, so the wrong answer reads as a right
		// one and nothing ever re-checks it.
		{
			name:      "a year-less date naming the publishing meeting itself",
			title:     "Minutes of the meeting of July 15",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "a year-less future date does not wrap",
			title:     "Approve the Minutes and set the next meeting for September 2",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "a year-less continuation date does not wrap",
			title:     "Draft Minutes, continued to August 5",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// 2025-12-27 is exactly 200 days before 2026-07-15.
			name:      "year-less at the bound resolves",
			title:     "Item 4 December 27 Minutes",
			published: d(2026, time.July, 15),
			want:      d(2025, time.December, 27),
			wantOK:    true,
		},
		{
			name:      "year-less one day past the bound refuses",
			title:     "Item 4 December 26 Minutes",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// An EXPLICIT year keeps the wider bound: nothing is being guessed.
			name:      "explicit year beyond the year-less bound still resolves",
			title:     "Minutes of the December 26, 2025 Meeting",
			published: d(2026, time.July, 15),
			want:      d(2025, time.December, 26),
			wantOK:    true,
		},

		// --- title and URL are separate strings ---
		{
			name:      "a month in the title cannot pair with a day in the URL",
			title:     "Board Meeting Minutes for December",
			url:       "https://example.org/sites/default/files/10-minutes.pdf",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},

		// --- URL decoding and what counts as the final segment ---
		{
			// Decoding twice turns "%252d" into "-" and synthesizes an ISO date
			// the stored path does not contain.
			name:      "percent-decoding happens once",
			url:       "https://example.org/files/2026-06%252d03-minutes.pdf",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "a trailing slash is not a filename",
			url:       "https://example.org/2026-06-03/",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "and neither is the directory in front of one",
			url:       "https://example.org/2026-06-03/download",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			// Decoding once is still decoding: sfcta writes "June%2023Minutes".
			name:      "a single decode still runs",
			url:       "https://www.sfcta.org/sites/default/files/2026-07/SFCTA_CAC_Item3_June%2024Minutes_2026-07-22.pdf",
			published: d(2026, time.July, 22),
			want:      d(2026, time.June, 24),
			wantOK:    true,
		},

		// --- the ambiguity rule must SEE the second date ---
		//
		// Spelling the boundary as (?:[^0-9]|$) consumed the separator, so a
		// second date one character away was never matched and "exactly one
		// survivor" returned the first.
		{
			name:      "two dates separated by one hyphen",
			title:     "Minutes of 5.20.2026-6.17.2026",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
		{
			name:      "two dates separated by one comma",
			title:     "Minutes 6.17.2026,7.15.2026",
			published: d(2026, time.August, 1),
			wantOK:    false,
		},
		{
			// The same string on 2026-07-15: 7.15.2026 is the publishing
			// meeting's own date and is dropped, which leaves one survivor
			// legitimately. Both dates are still seen.
			name:      "one of two adjacent dates is the publishing meeting's own",
			title:     "Minutes 6.17.2026,7.15.2026",
			published: d(2026, time.July, 15),
			want:      d(2026, time.June, 17),
			wantOK:    true,
		},
		{
			name:      "two month-name dates separated by one slash",
			title:     "Minutes June 23/July 14",
			published: d(2026, time.July, 15),
			wantOK:    false,
		},
	}

	runCoveredDateCases(t, cases)
}

func runCoveredDateCases(t *testing.T, cases []struct {
	name      string
	title     string
	url       string
	published time.Time
	want      time.Time
	wantOK    bool
}) {
	t.Helper()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CoveredDate(tc.title, tc.url, tc.published)
			if ok != tc.wantOK {
				t.Fatalf("CoveredDate(%q, %q, %s) ok = %v, want %v (got date %s)",
					tc.title, tc.url, tc.published.Format(time.DateOnly), ok, tc.wantOK, got.Format(time.DateOnly))
			}
			if ok && !got.Equal(tc.want) {
				t.Errorf("CoveredDate(%q, %q, %s) = %s, want %s",
					tc.title, tc.url, tc.published.Format(time.DateOnly),
					got.Format(time.DateOnly), tc.want.Format(time.DateOnly))
			}
		})
	}
}

// TestCivilIsWhyStartUTCIsNotEnough pins the timezone rule. An evening meeting's
// UTC instant falls on the NEXT calendar day, so passing StartUTC straight into
// CoveredDate would stop the "drop the meeting's own date" rule from firing —
// silently, and for every evening-meeting body at once.
func TestCivilIsWhyStartUTCIsNotEnough(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	// 5:30pm Pacific on 2026-05-19 is 2026-05-20T00:30Z.
	startUTC := time.Date(2026, time.May, 20, 0, 30, 0, 0, time.UTC)

	if got := Civil(startUTC, la); !got.Equal(d(2026, time.May, 19)) {
		t.Fatalf("Civil = %s, want 2026-05-19", got.Format(time.DateOnly))
	}

	title := "2026-05-19 MTAB Minutes.pdf" // the meeting's OWN minutes
	if _, ok := CoveredDate(title, "", Civil(startUTC, la)); ok {
		t.Error("with the civil date, a document naming the meeting's own date must yield nothing")
	}
	// The bug this guards: using the raw UTC day makes 05-19 look like a
	// different, earlier meeting and re-attributes the document. Asserted, not
	// logged — a premise check that passes either way pins nothing.
	if _, ok := CoveredDate(title, "", startUTC); !ok {
		t.Error("premise broken: a raw StartUTC no longer misreads the meeting's own minutes as another meeting's")
	}
	// And the rule the civil date makes work: naming the meeting's own date is
	// what tells this document apart from one that names no date at all.
	if !NamesPublishedDate(title, "", Civil(startUTC, la)) {
		t.Error("a document naming the meeting's own date must be distinguishable from one naming none")
	}
}

func TestCivilZero(t *testing.T) {
	if got := Civil(time.Time{}, time.UTC); !got.IsZero() {
		t.Errorf("Civil(zero) = %s, want zero", got)
	}
}

// TestCivilNilLocation pins the nil-loc contract: UTC, not a panic. Callers pass
// a source's *time.Location straight through, and a source whose zone failed
// to load hands over nil.
func TestCivilNilLocation(t *testing.T) {
	// 00:30Z on May 20 is still May 20 in UTC — the same instant Civil reduces
	// to May 19 in Pacific.
	startUTC := time.Date(2026, time.May, 20, 0, 30, 0, 0, time.UTC)
	if got := Civil(startUTC, nil); !got.Equal(d(2026, time.May, 20)) {
		t.Errorf("Civil(_, nil) = %s, want 2026-05-20", got.Format(time.DateOnly))
	}
}

// TestNamesPublishedDate covers the signal CoveredDate throws away: it returns
// false both when a document names no date and when the only date it names is
// the publishing meeting's own, and only the second is evidence the document is
// this meeting's record.
func TestNamesPublishedDate(t *testing.T) {
	cases := []struct {
		name      string
		title     string
		url       string
		published time.Time
		want      bool
	}{
		{
			name:      "sfmta minutes naming the meeting's own date",
			title:     "2026-05-19 MTAB Minutes.pdf",
			url:       "https://www.sfmta.com/media/99999/download?inline",
			published: d(2026, time.May, 19),
			want:      true,
		},
		{
			name:      "sfmta minutes naming the prior meeting",
			title:     "2026-05-05 MTAB Minutes.pdf",
			url:       "https://www.sfmta.com/media/45051/download?inline",
			published: d(2026, time.May, 19),
			want:      false,
		},
		{
			name:      "no date anywhere",
			title:     "Minutes PDF",
			url:       "https://www.sfmta.com/media/45051/download?inline",
			published: d(2026, time.May, 19),
			want:      false,
		},
		{
			name:      "cac two-digit year names its own date",
			title:     "6-4-26 CAC Minutes.pdf",
			published: d(2026, time.June, 4),
			want:      true,
		},
		{
			// A year-less match is one twelve-month wrap away from a different
			// real meeting, and being wrong here types another meeting's minutes
			// as this meeting's own. Not evidence.
			name:      "a year-less date is not evidence",
			title:     "May 19 Minutes",
			published: d(2026, time.May, 19),
			want:      false,
		},
		{
			name:      "a zero publishing date is never named",
			title:     "2026-05-19 MTAB Minutes.pdf",
			published: time.Time{},
			want:      false,
		},
		{
			// The URL carries the node's own date, but the title names June 23 —
			// an earlier meeting this document could cover. Any resolvable earlier
			// date vetoes: this string is CoveredDate's business (which reads it as
			// the June 23 meeting's minutes), never promotion evidence.
			name:      "publishing date plus one earlier date",
			title:     "Item2_June 23Minutes",
			url:       "https://www.sfcta.org/sites/default/files/2026-07/SFCTA_Board_Item2_June%2023Minutes_2026-07-14.pdf",
			published: d(2026, time.July, 14),
			want:      false,
		},
		{
			// CoveredDate declines this as ambiguous (two earlier survivors).
			// The decline must not turn into promotion just because the
			// publishing date is also named: the earlier dates are real
			// meetings' minutes.
			name:      "publishing date plus two earlier dates",
			title:     "2026-05-19 MTAB Minutes of 2026-05-05 and 2026-04-21.pdf",
			published: d(2026, time.May, 19),
			want:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NamesPublishedDate(tc.title, tc.url, tc.published); got != tc.want {
				t.Errorf("NamesPublishedDate(%q, %q, %s) = %v, want %v",
					tc.title, tc.url, tc.published.Format(time.DateOnly), got, tc.want)
			}
		})
	}
}
