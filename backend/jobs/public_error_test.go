package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestPublicMessage(t *testing.T) {
	raw := errors.New("pdftotext: exit status 1 (stderr: Syntax Error: Couldn't find trailer dictionary)")
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"raw tool error", raw, GenericFailure},
		{"wrapped raw", fmt.Errorf("extract: %w", raw), GenericFailure},
		{"public", Public("This PDF couldn't be read.", raw), "This PDF couldn't be read."},
		{"public wrapped further", fmt.Errorf("job: %w", Public("No text.", nil)), "No text."},
		{"cancelled", fmt.Errorf("embed: %w", context.Canceled), CancelledFailure},
		{"out of AI credits", fmt.Errorf("embed chunks: %w", db.ErrAICreditsExhausted), AICreditsFailure},
		{"out of AI credits under a public message", Public("Indexing failed.", db.ErrAICreditsExhausted), AICreditsFailure},
	}
	for _, c := range cases {
		if got := PublicMessage(c.err); got != c.want {
			t.Errorf("%s: PublicMessage = %q, want %q", c.name, got, c.want)
		}
	}
	if !errors.Is(Public("x", raw), raw) {
		t.Error("Public must keep its cause for errors.Is")
	}
}
