package bibgen

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// ── LaTeX → Unicode ───────────────────────────────────────────
//
// Upstream BibTeX, Crossref's in particular, spells accented letters as TeX
// macros: M{\"u}ller, {\'E}tudes. Stripping the backslashes and braces, as a
// naive cleanup would, leaves M"uller and 'Etudes. decodeLaTeX turns the macros
// back into the characters they stand for before anything else is removed.

// accentMarks maps TeX accent commands to Unicode combining marks. Base letter
// plus mark is composed to a single code point by NFC afterwards.
var accentMarks = map[string]string{
	`"`: "̈", // diaeresis ü
	`'`: "́", // acute é
	"`": "̀", // grave è
	`^`: "̂", // circumflex ê
	`~`: "̃", // tilde ñ
	`=`: "̄", // macron ā
	`.`: "̇", // dot above ż
	`u`: "̆", // breve ă
	`v`: "̌", // caron č
	`H`: "̋", // double acute ő
	`r`: "̊", // ring å
	`c`: "̧", // cedilla ç
	`k`: "̨", // ogonek ą
	`d`: "̣", // dot below ạ
	`b`: "̱", // macron below
}

var (
	// \"u  \"{u}  {\"u}  \'{\i}  — a symbol accent, then the letter, braced or not.
	symbolAccent = regexp.MustCompile("\\\\([\"'`^~=.])\\s*(?:\\{\\s*(\\\\[ij]|[A-Za-z])\\s*\\}|(\\\\[ij]|[A-Za-z]))")
	// \c{c}  \v c  \u{a} — a letter accent needs a brace or a space before its
	// argument, or it would read as the start of a longer command.
	letterAccent = regexp.MustCompile(`\\([uvHrckdb])(?:\s*\{\s*(\\[ij]|[A-Za-z])\s*\}|\s+(\\[ij]|[A-Za-z]))`)
	// Letters with a command of their own: \ss, \o, \ae, … A trailing {} or
	// single space only terminates the command.
	namedLetter = regexp.MustCompile(`\\(ss|ae|AE|oe|OE|aa|AA|o|O|l|L|i|j)\b(?:\{\}|\s)?`)
	// \emph{x}, \textit{x}, \url{x}: formatting commands whose argument is the
	// text. The command goes; the braces are stripped with the rest.
	formatCommand = regexp.MustCompile(`\\[A-Za-z]+\*?\s*`)
)

var namedLetters = map[string]string{
	"ss": "ß", "ae": "æ", "AE": "Æ", "oe": "œ", "OE": "Œ", "aa": "å", "AA": "Å",
	"o": "ø", "O": "Ø", "l": "ł", "L": "Ł", "i": "ı", "j": "ȷ",
}

// symbols are the text-mode commands and escapes that stand for one character.
// Applied before brace stripping, so an escaped brace can survive it.
var symbols = strings.NewReplacer(
	`\textbackslash{}`, `\`,
	`\textasciitilde{}`, `~`,
	`\textasciicircum{}`, `^`,
	`\textendash{}`, `–`, `\textendash`, `–`,
	`\textemdash{}`, `—`, `\textemdash`, `—`,
	`\ldots{}`, `…`, `\ldots`, `…`, `\dots{}`, `…`, `\dots`, `…`,
	`\&`, `&`, `\%`, `%`, `\#`, `#`, `\_`, `_`,
	`\{`, "\uE000", `\}`, "\uE001",
	`---`, `—`,
	`~`, " ", // a TeX tie is a non-breaking space
)

var mathSpan = regexp.MustCompile(`\$[^$]*\$`)

// decodeLaTeX converts the TeX markup found in bibliographic fields to plain
// Unicode text. Inline math ("$O(n \log n)$") is left as written apart from
// its braces: its commands are notation, not formatting, and dropping them
// would change what the title says.
func decodeLaTeX(v string) string {
	if !strings.ContainsAny(v, `\{}~-`) {
		return v
	}
	v = strings.ReplaceAll(v, `\$`, "\uE002")
	var b strings.Builder
	last := 0
	for _, m := range mathSpan.FindAllStringIndex(v, -1) {
		b.WriteString(decodeText(v[last:m[0]]))
		b.WriteString(strings.NewReplacer("{", "", "}", "").Replace(v[m[0]:m[1]]))
		last = m[1]
	}
	b.WriteString(decodeText(v[last:]))
	return norm.NFC.String(strings.ReplaceAll(b.String(), "\uE002", "$"))
}

// decodeText decodes a run of text-mode TeX.
func decodeText(v string) string {
	v = symbolAccent.ReplaceAllStringFunc(v, func(m string) string {
		sub := symbolAccent.FindStringSubmatch(m)
		return accentBase(sub[2]+sub[3]) + accentMarks[sub[1]]
	})
	v = letterAccent.ReplaceAllStringFunc(v, func(m string) string {
		sub := letterAccent.FindStringSubmatch(m)
		return accentBase(sub[2]+sub[3]) + accentMarks[sub[1]]
	})
	v = namedLetter.ReplaceAllStringFunc(v, func(m string) string {
		return namedLetters[namedLetter.FindStringSubmatch(m)[1]]
	})
	v = symbols.Replace(v)
	v = formatCommand.ReplaceAllString(v, "")
	v = strings.NewReplacer("{", "", "}", "", `\`, "").Replace(v)
	v = strings.NewReplacer("\uE000", "{", "\uE001", "}").Replace(v)
	return norm.NFC.String(v)
}

// accentBase is the letter an accent sits on; the dotless \i and \j take the
// accent in place of their dot.
func accentBase(s string) string {
	switch s {
	case `\i`:
		return "i"
	case `\j`:
		return "j"
	}
	return s
}
