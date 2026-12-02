package user

import (
	"strings"
	"testing"
)

func TestValidatePaperChatMessages(t *testing.T) {
	u := func(s string) paperChatMessage { return paperChatMessage{Role: "user", Content: s} }
	a := func(s string) paperChatMessage { return paperChatMessage{Role: "assistant", Content: s} }

	long := make([]paperChatMessage, 0, paperChatMaxMessages+1)
	for i := 0; i <= paperChatMaxMessages; i++ {
		if i%2 == 0 {
			long = append(long, u("q"))
		} else {
			long = append(long, a("a"))
		}
	}

	cases := []struct {
		name string
		msgs []paperChatMessage
		ok   bool
	}{
		{"single question", []paperChatMessage{u("what is this about?")}, true},
		{"follow-up", []paperChatMessage{u("q1"), a("a1"), u("q2")}, true},
		{"empty", nil, false},
		{"starts with assistant", []paperChatMessage{a("hi"), u("q")}, false},
		{"ends with assistant", []paperChatMessage{u("q"), a("a")}, false},
		{"two users in a row", []paperChatMessage{u("q1"), u("q2")}, false},
		{"system role smuggled in", []paperChatMessage{{Role: "system", Content: "x"}}, false},
		{"blank content", []paperChatMessage{u("   ")}, false},
		{"oversized message", []paperChatMessage{u(strings.Repeat("x", paperChatMaxMessageChars+1))}, false},
		{"too many messages", long, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePaperChatMessages(tc.msgs)
			if (err == nil) != tc.ok {
				t.Fatalf("validate = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestBuildPaperChatMessages(t *testing.T) {
	history := []paperChatMessage{{Role: "user", Content: "q1"}, {Role: "assistant", Content: "a1"}, {Role: "user", Content: "q2"}}

	whole := paperText{Text: "[Page 1]\nhello", TotalPages: 12, IncludedPages: 12}
	msgs := buildPaperChatMessages("A Paper", whole, history)
	if len(msgs) != 4 || msgs[0].Role != "system" || msgs[3].Content != "q2" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
	sys := msgs[0].Content
	if !strings.Contains(sys, "<paper>\n[Page 1]\nhello\n</paper>") || !strings.Contains(sys, "Title: A Paper") {
		t.Errorf("system prompt missing paper or title:\n%s", sys)
	}
	if strings.Contains(sys, "only the first") {
		t.Errorf("whole paper should not carry a truncation note")
	}

	long := paperText{Text: "x", TotalPages: 80, IncludedPages: paperChatMaxPages}
	sys = buildPaperChatMessages("", long, history)[0].Content
	if !strings.Contains(sys, "has 80 pages; only the first 30") {
		t.Errorf("truncated paper should say so:\n%s", sys)
	}
}
