package meetingparse

import (
	"regexp"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/docdate"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// ClassifyDoc uses the link label, falling back to the title on ref.
// The caller chooses whether minutes normally record this meeting or a
// previous one. For prior minutes, only ref's title and URL decide the result,
// so a host can reproduce it later from the values it stored. Pass the civil
// date from docdate.Civil.
func ClassifyDoc(ref *meeting.ArtifactRef, label string, published time.Time, minutesDefault meeting.Kind) {
	ref.ItemLabel = ItemLabel(ref.Title, label)
	ref.Kind = kindFromText(label)
	if ref.Kind == meeting.KindOther {
		ref.Kind = kindFromText(ref.Title)
	}
	if ref.Kind != meeting.KindMinutes || minutesDefault == meeting.KindMinutes {
		return
	}
	if covers, ok := docdate.CoveredDate(ref.Title, ref.URL, published); ok {
		ref.Kind, ref.CoversDate = minutesDefault, covers
	} else if !docdate.NamesPublishedDate(ref.Title, ref.URL, published) {
		ref.Kind = minutesDefault
	}
}

func kindFromText(s string) meeting.Kind {
	t := strings.ToLower(s)
	switch {
	case strings.Contains(t, "agenda"):
		return meeting.KindAgenda
	case strings.Contains(t, "minutes"):
		return meeting.KindMinutes
	case strings.Contains(t, "resolution"):
		return meeting.KindResolution
	case strings.Contains(t, "presentation"), strings.Contains(t, "slide"):
		return meeting.KindPresentation
	case strings.Contains(t, "staff report"):
		return meeting.KindStaffReport
	default:
		return meeting.KindOther
	}
}

// itemLabelRe finds an agenda-item reference like "Item 10.1" anywhere in a
// string, including the middle of a filename.
var itemLabelRe = regexp.MustCompile(`(?i)\bitem\s+(\d+(?:\.\d+)?)`)

// ItemLabel returns a normalized "Item N[.M]" label from the first
// candidate string that contains one, or "" when none carries an item number.
func ItemLabel(candidates ...string) string {
	for _, s := range candidates {
		if m := itemLabelRe.FindStringSubmatch(s); m != nil {
			return "Item " + m[1]
		}
	}
	return ""
}
