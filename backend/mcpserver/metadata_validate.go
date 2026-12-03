package mcpserver

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	doiRe   = regexp.MustCompile(`^10\.\d{4,9}/\S+$`)
	pagesRe = regexp.MustCompile(`^([A-Za-z]{0,2}\d+[A-Za-z]?)(?:\s*[-\x{2010}-\x{2015}]+\s*([A-Za-z]{0,2}\d+[A-Za-z]?))?$`)
)

// doiPrefixes are the forms a DOI is commonly pasted in. The library stores
// the bare DOI, which every export and link builder assumes.
var doiPrefixes = []string{
	"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/",
	"doi.org/", "dx.doi.org/", "doi:", "DOI:", "doi ", "DOI ",
}

// normalizeDOI strips a resolver URL or "doi:" prefix and checks what is left
// is a DOI. An empty value is a request to clear the field and passes.
func normalizeDOI(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	for _, p := range doiPrefixes {
		if len(v) >= len(p) && strings.EqualFold(v[:len(p)], p) {
			v = strings.TrimSpace(v[len(p):])
			break
		}
	}
	if !doiRe.MatchString(v) {
		return "", fmt.Errorf("doi %q is not a DOI; expected the form 10.1234/abc (without https://doi.org/)", v)
	}
	return v, nil
}

// normalizeYear accepts a four-digit year between 1450 (printing) and next
// year (accepted papers carry the year they will appear).
func normalizeYear(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || len(v) != 4 || n < 1450 || n > time.Now().Year()+1 {
		return "", fmt.Errorf("year %q is not a publication year; expected four digits such as 2017", v)
	}
	return v, nil
}

// normalizePages accepts a single page or a range, written with any dash, and
// stores the range with a plain hyphen: "31–42" and "31--42" become "31-42".
// Article numbers and supplement pages ("e1234", "S12-S20") are allowed.
func normalizePages(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	m := pagesRe.FindStringSubmatch(v)
	if m == nil {
		return "", fmt.Errorf("pages %q is not a page range; expected a page such as '31' or a range such as '31-42'", v)
	}
	if m[2] == "" {
		return m[1], nil
	}
	return m[1] + "-" + m[2], nil
}

// checkLength rejects absurdly long values, which are a pasted abstract or a
// whole BibTeX entry in the wrong field rather than a correction.
func checkLength(field, v string, max int) error {
	if len([]rune(v)) > max {
		return fmt.Errorf("%s is %d characters long; at most %d are allowed", field, len([]rune(v)), max)
	}
	return nil
}
