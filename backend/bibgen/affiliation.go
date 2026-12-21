package bibgen

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ── Affiliations in author strings ────────────────────────────
//
// The first-page extractor reads a paper's author block, and a research
// paper's author block interleaves names with where each author works:
// "Louis Jannett, Ruhr University Bochum; Andreas Mayer, Heilbronn University
// of Applied Sciences; …". Parsed as a name list, every "Name, Affiliation"
// pair reads as "Family, Given", which renders as "Louis Jannett, R. U. B.".
// The helpers below recognise those affiliations so the parse can drop them.

// affiliationWords are the words that mark a string as an institution rather
// than a person. Matching is on whole, lowercased words: "Lab" is an
// affiliation, "Labrador" a surname.
var affiliationWords = map[string]bool{
	"university": true, "universität": true, "universitat": true, "université": true,
	"universite": true, "universidad": true, "universidade": true, "università": true,
	"universita": true, "universiteit": true, "uniwersytet": true, "univ": true,
	"hochschule": true, "fachhochschule": true, "polytechnic": true, "politecnico": true,
	"polytechnique": true, "college": true, "school": true, "academy": true,
	"institute": true, "institut": true, "instituto": true, "istituto": true,
	"department": true, "dept": true, "faculty": true, "laboratory": true,
	"laboratories": true, "lab": true, "labs": true, "research": true,
	"center": true, "centre": true, "centrum": true, "zentrum": true,
	"corporation": true, "corp": true, "inc": true, "ltd": true, "llc": true,
	"gmbh": true, "ag": true, "foundation": true, "hospital": true,
	"technologies": true, "systems": true, "company": true,
	"eth": true, "epfl": true, "cispa": true, "inria": true, "cnrs": true,
	"kaist": true, "mit": true, "ucl": true, "nist": true,
}

// affiliationNames are organisations that are named by themselves, with no
// word that gives them away: the companies whose staff co-author most
// computer-science papers. Matched against the whole segment.
var affiliationNames = map[string]bool{
	"google": true, "google deepmind": true, "deepmind": true, "microsoft": true,
	"meta": true, "facebook": true, "amazon": true, "apple": true, "ibm": true,
	"intel": true, "nvidia": true, "cisco": true, "huawei": true, "samsung": true,
	"alibaba": true, "tencent": true, "baidu": true, "bytedance": true,
	"openai": true, "anthropic": true, "cloudflare": true, "mozilla": true,
	"netflix": true, "uber": true, "oracle": true, "sap": true,
	"siemens": true, "bosch": true, "ericsson": true, "nokia": true,
	"qualcomm": true, "amd": true, "vmware": true, "salesforce": true,
	"adobe": true, "twitter": true, "linkedin": true, "yahoo": true, "paypal": true,
}

// locationNames are the places an affiliation line commonly ends with
// ("Ruhr University Bochum, Germany"). They are only dropped after an
// affiliation, since on their own they are ambiguous ("Georgia", "Jordan").
var locationNames = map[string]bool{
	"usa": true, "u.s.a.": true, "us": true, "united states": true, "uk": true,
	"u.k.": true, "united kingdom": true, "germany": true, "france": true,
	"switzerland": true, "austria": true, "italy": true, "spain": true,
	"portugal": true, "netherlands": true, "the netherlands": true, "belgium": true,
	"denmark": true, "sweden": true, "norway": true, "finland": true,
	"poland": true, "czech republic": true, "israel": true, "china": true,
	"japan": true, "korea": true, "south korea": true, "republic of korea": true,
	"singapore": true, "india": true, "australia": true, "canada": true,
	"brazil": true, "hong kong": true, "taiwan": true, "ireland": true,
	"greece": true, "luxembourg": true, "new zealand": true,
}

// IsAffiliation reports whether s names an institution rather than a person:
// "Ruhr University Bochum", "Google", "Dept. of Computer Science". It also
// holds for an e-mail address, the other thing author blocks carry.
func IsAffiliation(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if strings.Contains(s, "@") {
		return true
	}
	lower := strings.ToLower(s)
	if affiliationNames[lower] {
		return true
	}
	for _, w := range strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if affiliationWords[w] {
			return true
		}
	}
	return false
}

func isLocation(s string) bool {
	return locationNames[strings.ToLower(strings.TrimSpace(s))]
}

// dropAffiliations removes the affiliations from one comma-separated part of
// an author string: "Louis Jannett, Ruhr University Bochum, Germany" becomes
// "Louis Jannett". A place is only dropped when it follows an affiliation.
// Parenthesised affiliations — "Louis Jannett (Ruhr University Bochum)" — go
// too.
func dropAffiliations(s string) string {
	s = stripParenthesisedAffiliations(s)
	segs := strings.Split(s, ",")
	kept := make([]string, 0, len(segs))
	afterAffiliation := false
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		switch {
		case IsAffiliation(seg):
			afterAffiliation = true
			continue
		case afterAffiliation && isLocation(seg):
			continue
		}
		afterAffiliation = false
		kept = append(kept, seg)
	}
	return strings.Join(kept, ", ")
}

// stripParenthesisedAffiliations removes every "(…)" group that holds an
// affiliation, leaving one space where it stood.
//
// One pass over the string: an author field can be tens of kilobytes (a
// large collaboration's, or one written to be slow), and rebuilding the
// string for each group removed made this quadratic.
func stripParenthesisedAffiliations(s string) string {
	out := make([]byte, 0, len(s))
	rest := s
	for {
		open := strings.Index(rest, "(")
		if open < 0 {
			break
		}
		shut := strings.Index(rest[open:], ")")
		if shut < 0 {
			break
		}
		shut += open
		if !IsAffiliation(rest[open+1 : shut]) {
			// Keep the group, and look for another after it.
			out = append(out, rest[:shut+1]...)
			rest = rest[shut+1:]
			continue
		}
		out = append(out, rest[:open]...)
		for len(out) > 0 {
			r, size := utf8.DecodeLastRune(out)
			if !unicode.IsSpace(r) {
				break
			}
			out = out[:len(out)-size]
		}
		out = append(out, ' ')
		rest = strings.TrimLeftFunc(rest[shut+1:], unicode.IsSpace)
	}
	out = append(out, rest...)
	return strings.TrimSpace(string(out))
}
