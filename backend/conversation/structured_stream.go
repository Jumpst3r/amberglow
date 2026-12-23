package conversation

import (
	"encoding/json"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// StructuredStreamEmitter is a JSON-aware state machine that processes the
// streamed tokens of a structured (JSON schema) model output. It tracks the current
// position within the CitedAnswer schema and fires callbacks as meaningful
// fragments are completed.
//
// Expected JSON schema:
//
//	{"tldr": "...", "parts": [{"markdown": "...", "references": [{"source_index": N, "quote": "..."}], "figures": [N]}]}
type StructuredStreamEmitter struct {
	buf []byte // full accumulated JSON

	// JSON parser state
	inString   bool // currently inside a JSON string value
	escaping   bool // the previous char was a backslash inside a string
	afterColon bool // true after ':' — next token is a value, not a key

	// A \uXXXX escape being read: its hex digits so far (they may arrive in
	// separate chunks), and a high surrogate waiting for its low half.
	inUnicode     bool
	unicodeHex    []byte
	highSurrogate rune

	// String being collected (always, for both keys and values)
	stringBuf []byte
	// Whether the current string is a value (vs a key)
	stringIsValue bool

	// Which value string we're in (mutually exclusive, set when opening a value string)
	inTLDR     bool
	inMarkdown bool
	inQuote    bool

	// Number collection for source_index
	inSrcIndex bool
	numberBuf  []byte
	// inFigures is set inside a part's "figures" array, whose numbers go to
	// partFigures.
	inFigures bool

	// partsStreamed counts the "markdown" values streamed so far, so a blank
	// line is emitted between consecutive parts (as emitParsedAnswer does);
	// otherwise the client would join them into one block.
	partsStreamed int

	// The key name that was just completed (for identifying values)
	currentKey string

	// Schema context tracking
	keyStack   []string // stack tracking array context ("parts", "references")
	depthStack []int    // depth at which each array opened
	depth      int      // current brace/bracket nesting depth

	// Part state
	currentRefs   []AnswerReference
	currentRefObj AnswerReference
	// The markdown and references of the part object being read, held until
	// the object closes so OnPart sees the whole part whatever the key order.
	partMarkdown string
	partRefs     []AnswerReference
	partFigures  []int

	// Callbacks
	OnTLDR          func(tldr string)
	OnMarkdownDelta func(chunk string)
	OnPartEnd       func(refs []AnswerReference)
	// OnPart fires once per element of "parts", when its object closes, with
	// the part's complete markdown, references and figures.
	OnPart func(part AnswerPart)
}

// Write processes a chunk of streamed JSON tokens.
func (e *StructuredStreamEmitter) Write(chunk string) {
	for i := 0; i < len(chunk); i++ {
		c := chunk[i]
		e.buf = append(e.buf, c)

		if e.inString {
			if e.inUnicode {
				if decoded, done := e.readUnicodeEscape(c); done && decoded != "" {
					e.stringBuf = append(e.stringBuf, decoded...)
					if e.inMarkdown {
						e.emitMarkdownDelta(decoded)
					}
				}
				continue
			}
			if e.escaping {
				e.escaping = false
				if c == 'u' {
					e.inUnicode = true
					e.unicodeHex = e.unicodeHex[:0]
					continue
				}
				decoded := decodeEscape(c)
				e.stringBuf = append(e.stringBuf, decoded...)
				if e.inMarkdown {
					e.emitMarkdownDelta(decoded)
				}
				continue
			}
			if c == '\\' {
				e.escaping = true
				continue
			}
			if c == '"' {
				// End of string
				e.inString = false
				strVal := string(e.stringBuf)

				if e.inTLDR {
					e.inTLDR = false
					if e.OnTLDR != nil {
						e.OnTLDR(strVal)
					}
				} else if e.inMarkdown {
					e.inMarkdown = false
					e.partMarkdown = strVal
				} else if e.inQuote {
					e.inQuote = false
					e.currentRefObj.Quote = strVal
				} else if !e.stringIsValue {
					// This was a key string
					e.currentKey = strVal
				}
				e.afterColon = false
				continue
			}
			// Regular byte inside a string — always collect. A character of
			// several bytes is passed on byte by byte, as bytes: string(c)
			// would read each one as a character of its own.
			e.stringBuf = append(e.stringBuf, c)
			if e.inMarkdown {
				e.emitMarkdownDelta(string([]byte{c}))
			}
			continue
		}

		// Not inside a string
		switch c {
		case '"':
			e.inString = true
			e.escaping = false
			e.stringBuf = e.stringBuf[:0]
			e.stringIsValue = e.afterColon

			if e.afterColon {
				// Opening a value string — decide which tracked field this is
				switch e.currentKey {
				case "tldr":
					if !e.isInParts() {
						e.inTLDR = true
					}
				case "markdown":
					if e.isInParts() && !e.isInReferences() {
						e.inMarkdown = true
						e.partsStreamed++
						if e.partsStreamed > 1 {
							e.emitMarkdownDelta("\n\n")
						}
					}
				case "quote":
					if e.isInReferences() {
						e.inQuote = true
					}
				}
			}

		case ':':
			e.afterColon = true
			if e.currentKey == "source_index" && e.isInReferences() {
				e.inSrcIndex = true
				e.numberBuf = e.numberBuf[:0]
			}

		case '{':
			e.depth++
			e.afterColon = false

		case '}':
			e.finalizePendingNumber()
			e.depth--
			e.afterColon = false
			if e.isInReferences() {
				e.currentRefs = append(e.currentRefs, e.currentRefObj)
				e.currentRefObj = AnswerReference{}
			} else if n := len(e.keyStack); n > 0 && e.keyStack[n-1] == "parts" && e.depth == e.depthStack[n-1] {
				// A part object inside the parts array just closed.
				if e.OnPart != nil {
					e.OnPart(AnswerPart{Markdown: e.partMarkdown, References: e.partRefs, Figures: e.partFigures})
				}
				e.partMarkdown = ""
				e.partRefs = nil
				e.partFigures = nil
			}

		case '[':
			e.depth++
			if e.afterColon {
				if e.currentKey == "parts" {
					e.keyStack = append(e.keyStack, "parts")
					e.depthStack = append(e.depthStack, e.depth)
				} else if e.currentKey == "references" && e.isInParts() {
					e.keyStack = append(e.keyStack, "references")
					e.depthStack = append(e.depthStack, e.depth)
					e.currentRefs = nil
				} else if e.currentKey == "figures" && e.isInParts() && !e.isInReferences() {
					e.inFigures = true
					e.numberBuf = e.numberBuf[:0]
				}
			}
			e.afterColon = false

		case ']':
			e.finalizePendingNumber()
			e.inFigures = false
			e.depth--
			e.afterColon = false
			if len(e.keyStack) > 0 && e.depthStack[len(e.depthStack)-1] == e.depth+1 {
				top := e.keyStack[len(e.keyStack)-1]
				e.keyStack = e.keyStack[:len(e.keyStack)-1]
				e.depthStack = e.depthStack[:len(e.depthStack)-1]
				if top == "references" {
					e.partRefs = make([]AnswerReference, len(e.currentRefs))
					copy(e.partRefs, e.currentRefs)
					if e.OnPartEnd != nil {
						refs := make([]AnswerReference, len(e.currentRefs))
						copy(refs, e.currentRefs)
						e.OnPartEnd(refs)
					}
					e.currentRefs = nil
				}
			}

		case ',':
			e.finalizePendingNumber()
			e.afterColon = false

		case ' ', '\n', '\r', '\t':
			// whitespace — don't change afterColon

		default:
			if (e.inSrcIndex || e.inFigures) && c >= '0' && c <= '9' {
				e.numberBuf = append(e.numberBuf, c)
			}
		}
	}
}

// decodeEscape returns what a JSON escape other than \uXXXX stands for.
func decodeEscape(c byte) string {
	switch c {
	case '"':
		return "\""
	case '\\':
		return "\\"
	case 'n':
		return "\n"
	case 't':
		return "\t"
	case 'r':
		return "\r"
	case 'b':
		return "\b"
	case 'f':
		return "\f"
	case '/':
		return "/"
	default:
		return string(c)
	}
}

// readUnicodeEscape takes the next hex digit of a \uXXXX escape. Once it has
// all four it reports done, with the character, or "" for the high half of a
// surrogate pair (the character comes with the low half, the next escape).
func (e *StructuredStreamEmitter) readUnicodeEscape(c byte) (string, bool) {
	e.unicodeHex = append(e.unicodeHex, c)
	if len(e.unicodeHex) < 4 {
		return "", false
	}
	e.inUnicode = false
	cp, err := strconv.ParseUint(string(e.unicodeHex), 16, 32)
	if err != nil {
		e.highSurrogate = 0
		return "", true
	}
	r := rune(cp)
	high := e.highSurrogate
	e.highSurrogate = 0
	switch {
	case r >= 0xD800 && r < 0xDC00:
		e.highSurrogate = r
		return "", true
	case r >= 0xDC00 && r < 0xE000:
		if high == 0 {
			return string(utf8.RuneError), true
		}
		return string(utf16.DecodeRune(high, r)), true
	}
	return string(r), true
}

func (e *StructuredStreamEmitter) finalizePendingNumber() {
	if e.inFigures {
		if n, err := strconv.Atoi(string(e.numberBuf)); err == nil {
			e.partFigures = append(e.partFigures, n)
		}
		e.numberBuf = e.numberBuf[:0]
		return
	}
	if e.inSrcIndex && len(e.numberBuf) > 0 {
		n, _ := strconv.Atoi(string(e.numberBuf))
		e.currentRefObj.SourceIndex = n
		e.numberBuf = e.numberBuf[:0]
	}
	e.inSrcIndex = false
}

func (e *StructuredStreamEmitter) isInParts() bool {
	for _, k := range e.keyStack {
		if k == "parts" {
			return true
		}
	}
	return false
}

func (e *StructuredStreamEmitter) isInReferences() bool {
	if len(e.keyStack) == 0 {
		return false
	}
	return e.keyStack[len(e.keyStack)-1] == "references"
}

func (e *StructuredStreamEmitter) emitMarkdownDelta(s string) {
	if e.OnMarkdownDelta != nil {
		e.OnMarkdownDelta(s)
	}
}

// FullJSON returns the accumulated JSON string.
func (e *StructuredStreamEmitter) FullJSON() string {
	return string(e.buf)
}

// ParsedAnswer parses the complete accumulated JSON into a CitedAnswer.
func (e *StructuredStreamEmitter) ParsedAnswer() (*CitedAnswer, error) {
	var answer CitedAnswer
	if err := json.Unmarshal(e.buf, &answer); err != nil {
		return nil, err
	}
	return &answer, nil
}
