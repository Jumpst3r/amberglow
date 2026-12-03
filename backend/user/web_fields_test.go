package user

import "testing"

func TestNormalizeWebFields(t *testing.T) {
	body := map[string]string{"source_url": " example.org/page ", "access_date": "7.12.2021", "pub_date": "April 8, 2015"}
	if msg := normalizeWebFields(body); msg != "" {
		t.Fatalf("unexpected error %q", msg)
	}
	if body["source_url"] != "https://example.org/page" {
		t.Errorf("source_url = %q", body["source_url"])
	}
	if body["access_date"] != "2021-12-07" {
		t.Errorf("access_date = %q", body["access_date"])
	}
	if body["pub_date"] != "2015-04-08" || body["pub_year"] != "2015" {
		t.Errorf("pub_date = %q, pub_year = %q", body["pub_date"], body["pub_year"])
	}

	for _, bad := range []map[string]string{
		{"source_url": "javascript:alert(1)"},
		{"source_url": "ftp://example.org/x"},
		{"access_date": "2021"},
		{"pub_date": "someday"},
	} {
		if msg := normalizeWebFields(bad); msg == "" {
			t.Errorf("%v accepted", bad)
		}
	}

	cleared := map[string]string{"pub_date": "", "source_url": ""}
	if msg := normalizeWebFields(cleared); msg != "" || cleared["pub_year"] != "" || cleared["source_url"] != "" {
		t.Errorf("clearing: %q %v", msg, cleared)
	}
}

func TestWebPageFileName(t *testing.T) {
	if got := webPageFileName(`A/B: "C"?`); got != "A_B_ _C__.pdf" {
		t.Errorf("got %q", got)
	}
	if got := webPageFileName("  "); got != "web page.pdf" {
		t.Errorf("got %q", got)
	}
}
