package directed

import (
	"strings"
	"testing"
)

func TestDecodeResult(t *testing.T) {
	for _, test := range []struct {
		input string
		want  string
	}{
		{`{"complete":true,"meetings":[{"problems":[{"scope":"documents","detail":"missing"}]}]}`, ""},
		{`{"complete":false,"problems":[{"scope":"listing","detail":"missing","retryable":true}]}`, ""},
		{`{"complete":true,"extra":42}`, "unknown field"},
		{`{"complete":true,"meetings":[{"unexpected":42}]}`, "unknown field"},
		{`{}`, "complete field"},
		{`{"complete":null}`, "complete field"},
		{`{"complete":"false"}`, "decode directed result"},
		{`{"complete":true} {}`, "unexpected data"},
		{`{"complete":true} junk`, "unexpected data"},
		{`{"complete":true,"problems":[{"scope":"listing","detail":"missing"}]}`, "cannot have top-level problems"},
		{`{"complete":false}`, "requires a top-level problem"},
		{`{"complete":false,"problems":[{"scope":" ","detail":"missing"}]}`, "scope and detail"},
		{`{"complete":false,"problems":[{"scope":"listing","detail":""}]}`, "scope and detail"},
		{strings.Repeat(" ", MaxOutputFrame+1), "size limit"},
	} {
		_, err := DecodeResult([]byte(test.input))
		if test.want == "" {
			if err != nil {
				t.Errorf("DecodeResult(%q): %v", test.input, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("DecodeResult (%d input bytes): got %v, want %q", len(test.input), err, test.want)
		}
	}
}
