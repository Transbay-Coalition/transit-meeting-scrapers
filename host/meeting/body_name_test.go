package meeting

import "testing"

func TestDisplayBodyName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Board of Directors", "Board of Directors"},
		{"Transit Security Advisory Committee ", "Transit Security Advisory Committee"},
		{"  Board  of   Directors  ", "Board of Directors"},
		{"Board of Directors", "Board of Directors"}, // &nbsp;, as goquery decodes it
		{"Board\nof\tDirectors", "Board of Directors"},
		{"   ", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := DisplayBodyName(c.in); got != c.want {
			t.Errorf("DisplayBodyName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeBodyName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Board of Directors", "board-of-directors"},
		{"Citizens Advisory Council (CAC)", "citizens-advisory-council-cac"},
		{"Finance-Auditing Committee", "finance-auditing-committee"},
		{"Transit Security Advisory Committee ", "transit-security-advisory-committee"},
		{"BOARD OF DIRECTORS", "board-of-directors"},
		{"District 3 Committee", "district-3-committee"},
		{"---", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := NormalizeBodyName(c.in); got != c.want {
			t.Errorf("NormalizeBodyName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The variants below are the ones that named a body by lottery in prod: the
// store tells a cosmetic variant from a rename by comparing canonical forms, so
// each group has to collapse to one.
func TestNormalizeBodyNameFoldsCosmeticVariants(t *testing.T) {
	groups := [][]string{
		{
			"Citizens' Advisory Council (CAC)",
			"Citizens Advisory Council (CAC)",
			"Citizens’ Advisory Council (CAC)", // curly apostrophe
			"citizens advisory council (cac)",
			"Citizens  Advisory  Council (CAC) ",
		},
		{
			"Board of Directors",
			"Board of Directors ",
			"board of directors",
		},
	}
	for _, g := range groups {
		want := NormalizeBodyName(g[0])
		if want == "" {
			t.Fatalf("group %q normalizes to empty", g[0])
		}
		for _, v := range g[1:] {
			if got := NormalizeBodyName(v); got != want {
				t.Errorf("NormalizeBodyName(%q) = %q, want %q (same body as %q)", v, got, want, g[0])
			}
		}
	}
}

// A genuine rename must survive the fold, or the store would never apply one.
func TestNormalizeBodyNameKeepsRealDistinctions(t *testing.T) {
	distinct := []string{
		"Board of Directors",
		"Vision Zero Committee",
		"Street Safety Committee",
		"Train Control Upgrade Project Committee",
		"Citizens Advisory Council (CAC)",
		"Finance Committee",
		"Finance and Administration Committee",
	}
	seen := map[string]string{}
	for _, name := range distinct {
		got := NormalizeBodyName(name)
		if prev, dup := seen[got]; dup {
			t.Errorf("NormalizeBodyName folded %q and %q onto %q", prev, name, got)
		}
		seen[got] = name
	}
}

func TestNormalizeBodyNameIdempotent(t *testing.T) {
	for _, in := range []string{"Citizens' Advisory Council (CAC)", "Board of Directors ", "", "---"} {
		once := NormalizeBodyName(in)
		if twice := NormalizeBodyName(once); twice != once {
			t.Errorf("NormalizeBodyName(%q): %q then %q, want stable", in, once, twice)
		}
	}
}
