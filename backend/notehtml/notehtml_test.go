package notehtml

import "testing"

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		`<div data-schema-version="9"><p>Hello <b>world</b></p></div>`:               `<p>Hello <strong>world</strong></p>`,
		`<p onclick="x()">a<script>alert(1)</script></p>`:                            `<p>a</p>`,
		`<a href="javascript:alert(1)">x</a> <a href="https://e.org/?a=1&b=2">y</a>`: `<a>x</a> <a href="https://e.org/?a=1&amp;b=2">y</a>`,
		`<h5>Deep</h5><img src=x onerror=y><span style="c">t &lt;3</span>`:           `<h3>Deep</h3>t &lt;3`,
		`<p> </p><style>p{}</style>`:                                                 ``,
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}
