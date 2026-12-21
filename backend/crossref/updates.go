package crossref

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Editorial notice types that change whether a paper should be cited, as
// Crossref names them in a work's "updated-by" list. Corrections and errata
// are left out on purpose: they fix a paper, they do not withdraw it, and
// flagging every corrected paper would bury the retractions.
const (
	UpdateRetraction          = "retraction"
	UpdatePartialRetraction   = "partial_retraction"
	UpdateWithdrawal          = "withdrawal"
	UpdateRemoval             = "removal"
	UpdateExpressionOfConcern = "expression_of_concern"
)

// updateSeverity orders the notices, most serious first, so a paper with an
// expression of concern that was later retracted is reported as retracted.
var updateSeverity = map[string]int{
	UpdateRetraction:          5,
	UpdateWithdrawal:          4,
	UpdateRemoval:             4,
	UpdatePartialRetraction:   3,
	UpdateExpressionOfConcern: 2,
}

// Update is one editorial notice recorded against a work.
type Update struct {
	// Type is one of the Update* constants.
	Type string `json:"type"`
	// NoticeDOI is the DOI of the notice itself; it may be empty for a
	// Retraction Watch entry whose notice has no DOI.
	NoticeDOI string `json:"notice_doi"`
	// Date is when the notice was issued, as YYYY, YYYY-MM or YYYY-MM-DD.
	Date string `json:"date"`
	// Source is "retraction-watch" or "publisher" (Crossref's own labels).
	Source string `json:"source"`
}

type rawUpdate struct {
	DOI     string    `json:"DOI"`
	Type    string    `json:"type"`
	Source  string    `json:"source"`
	Updated rawIssued `json:"updated"`
}

// WorkUpdates returns the retraction-class notices Crossref records against a
// DOI: those it holds from the publisher, and those from the Retraction Watch
// database, which Crossref has carried since 2023. It returns nil with no
// error when there are none, or when Crossref has no record for the DOI.
func (c *Client) WorkUpdates(ctx context.Context, doi string) ([]Update, error) {
	doi = strings.TrimSpace(doi)
	if doi == "" {
		return nil, fmt.Errorf("crossref: empty DOI")
	}
	if !plausibleDOI(doi) {
		return nil, fmt.Errorf("crossref: %q is not a DOI", doi)
	}
	body, err := c.get(ctx, baseURL+"/works/"+strings.ReplaceAll(url.PathEscape(doi), "%2F", "/"))
	if err != nil || body == nil {
		return nil, err
	}
	return parseWorkUpdates(body)
}

func parseWorkUpdates(body []byte) ([]Update, error) {
	var parsed struct {
		Message struct {
			UpdatedBy []rawUpdate `json:"updated-by"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("crossref: unmarshal work: %w", err)
	}
	var out []Update
	seen := map[string]bool{}
	for _, u := range parsed.Message.UpdatedBy {
		typ := normalizeUpdateType(u.Type)
		if _, ok := updateSeverity[typ]; !ok {
			continue
		}
		notice := strings.ToLower(strings.TrimSpace(u.DOI))
		// The same notice is often listed twice, once per source.
		key := typ + "|" + notice
		if notice != "" && seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Update{
			Type:      typ,
			NoticeDOI: notice,
			Date:      formatDateParts(u.Updated.DateParts),
			Source:    strings.TrimSpace(u.Source),
		})
	}
	return out, nil
}

// normalizeUpdateType folds the spellings seen in the wild ("Retraction",
// "expression-of-concern", "partial retraction") onto Crossref's own.
func normalizeUpdateType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	t = strings.NewReplacer("-", "_", " ", "_").Replace(t)
	switch t {
	case "retracted":
		return UpdateRetraction
	case "withdrawn":
		return UpdateWithdrawal
	case "removed":
		return UpdateRemoval
	}
	return t
}

// MostSevereUpdate picks the notice that matters most to a reader, preferring
// the earlier-issued one between two of the same kind. Nil when there are none.
func MostSevereUpdate(updates []Update) *Update {
	var best *Update
	for i := range updates {
		u := &updates[i]
		if best == nil || updateSeverity[u.Type] > updateSeverity[best.Type] ||
			(updateSeverity[u.Type] == updateSeverity[best.Type] && u.Date != "" && (best.Date == "" || u.Date < best.Date)) {
			best = u
		}
	}
	if best == nil {
		return nil
	}
	v := *best
	return &v
}

func formatDateParts(parts [][]int) string {
	if len(parts) == 0 || len(parts[0]) == 0 || parts[0][0] <= 0 {
		return ""
	}
	p := parts[0]
	switch {
	case len(p) >= 3 && p[1] > 0 && p[2] > 0:
		return fmt.Sprintf("%04d-%02d-%02d", p[0], p[1], p[2])
	case len(p) >= 2 && p[1] > 0:
		return fmt.Sprintf("%04d-%02d", p[0], p[1])
	}
	return fmt.Sprintf("%04d", p[0])
}
