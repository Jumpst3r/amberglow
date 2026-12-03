package bibgen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A date as precisely as it is known: a year, a year and month, or a full
// date. Web pages are cited with their full date where they carry one, and
// always with the day they were read.

// Date is a calendar date of which only the year is required.
type Date struct {
	Year  int
	Month int // 1–12, or 0
	Day   int // 1–31, or 0 (always 0 when Month is)
}

// ISO renders the date as "2015", "2015-04" or "2015-04-08"; "" for none.
func (d Date) ISO() string {
	switch {
	case d.Year == 0:
		return ""
	case d.Month == 0:
		return fmt.Sprintf("%04d", d.Year)
	case d.Day == 0:
		return fmt.Sprintf("%04d-%02d", d.Year, d.Month)
	default:
		return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
	}
}

// Parts is the date as CSL-JSON date-parts.
func (d Date) Parts() []int {
	switch {
	case d.Year == 0:
		return nil
	case d.Month == 0:
		return []int{d.Year}
	case d.Day == 0:
		return []int{d.Year, d.Month}
	default:
		return []int{d.Year, d.Month, d.Day}
	}
}

var (
	// 2015, 2015-04, 2015-04-08, 2015/04/08, and ISO date-times.
	isoDate = regexp.MustCompile(`^(\d{4})(?:[-/](\d{1,2})(?:[-/](\d{1,2}))?)?(?:[T ].*)?$`)
	// 08.04.2015 and 8.4.2015: day first, the way German and most of Europe
	// write it.
	dottedDMY = regexp.MustCompile(`^(\d{1,2})\.\s*(\d{1,2})\.\s*(\d{4})$`)
	// 04.2015, 04/2015, 4/2015: a month and a year.
	monthYear = regexp.MustCompile(`^(\d{1,2})[./](\d{4})$`)
	// "April 8, 2015", "Juni 12, 2020", "8 April 2015", "8. April 2015",
	// "April 2015", "Sep. 2021".
	namedMDY = regexp.MustCompile(`^([\p{L}]+)\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})$`)
	namedDMY = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th)?\.?\s+([\p{L}]+)\.?,?\s+(\d{4})$`)
	namedMY  = regexp.MustCompile(`^([\p{L}]+)\.?,?\s+(\d{4})$`)
)

// German month names whose first three letters are not the English ones.
var germanMonths = map[string]int{"mär": 3, "mai": 5, "okt": 10, "dez": 12}

// monthByName reads a full or abbreviated month name in English or German.
func monthByName(s string) int {
	s = strings.ToLower(strings.TrimSpace(s))
	r := []rune(s)
	if len(r) < 3 {
		return 0
	}
	p := string(r[:3])
	if m, ok := monthNames[p]; ok {
		return m
	}
	if m, ok := germanMonths[p]; ok {
		return m
	}
	if p == "mae" { // "Maerz"
		return 3
	}
	return 0
}

// ParseDate reads a date written the ways Zotero libraries hold them
// ("2015-04-08", "April 8, 2015", "08.04.2015", "September 2021", "2015", an
// ISO date-time). A date it cannot read in full gives what it can — at least
// the year when there is one — and an impossible month or day is dropped
// rather than kept. A slashed day/month order it cannot tell apart
// ("04/08/2015") gives only the year.
func ParseDate(s string) Date {
	s = strings.TrimSpace(s)
	if s == "" {
		return Date{}
	}
	atoi := func(v string) int { n, _ := strconv.Atoi(v); return n }
	var d Date
	switch {
	case isoDate.MatchString(s):
		m := isoDate.FindStringSubmatch(s)
		d = Date{Year: atoi(m[1]), Month: atoi(m[2]), Day: atoi(m[3])}
	case dottedDMY.MatchString(s):
		m := dottedDMY.FindStringSubmatch(s)
		d = Date{Year: atoi(m[3]), Month: atoi(m[2]), Day: atoi(m[1])}
	case monthYear.MatchString(s):
		m := monthYear.FindStringSubmatch(s)
		d = Date{Year: atoi(m[2]), Month: atoi(m[1])}
	case namedMDY.MatchString(s) && monthByName(namedMDY.FindStringSubmatch(s)[1]) > 0:
		m := namedMDY.FindStringSubmatch(s)
		d = Date{Year: atoi(m[3]), Month: monthByName(m[1]), Day: atoi(m[2])}
	case namedDMY.MatchString(s) && monthByName(namedDMY.FindStringSubmatch(s)[2]) > 0:
		m := namedDMY.FindStringSubmatch(s)
		d = Date{Year: atoi(m[3]), Month: monthByName(m[2]), Day: atoi(m[1])}
	case namedMY.MatchString(s) && monthByName(namedMY.FindStringSubmatch(s)[1]) > 0:
		m := namedMY.FindStringSubmatch(s)
		d = Date{Year: atoi(m[2]), Month: monthByName(m[1])}
	default:
		return Date{Year: parseYear(s)}
	}
	return d.valid()
}

// valid drops whatever part of the date cannot exist.
func (d Date) valid() Date {
	if d.Year < 1000 || d.Year > 9999 {
		return Date{}
	}
	if d.Month < 1 || d.Month > 12 {
		return Date{Year: d.Year}
	}
	if d.Day < 1 || d.Day > daysIn(d.Year, d.Month) {
		d.Day = 0
	}
	return d
}

func daysIn(year, month int) int {
	return time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// NormalizeDate is ParseDate rendered as ISO ("2015-04-08"); "" when s holds
// no year.
func NormalizeDate(s string) string { return ParseDate(s).ISO() }

// NormalizeAccessDate reads the day a web page was read. Only a full date
// counts: "accessed 2021" says nothing a reader can use.
func NormalizeAccessDate(s string) string {
	d := ParseDate(s)
	if d.Day == 0 {
		return ""
	}
	return d.ISO()
}
