package db

import (
	"os"
	"strconv"
	"time"
)

// CountRow is a labelled count.
type CountRow struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// ScanCounts appends the (label, count) rows q returns to dst.
func ScanCounts(dst *[]CountRow, q string, args ...any) error {
	rows, err := DB.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r CountRow
		if err := rows.Scan(&r.Key, &r.Count); err != nil {
			return err
		}
		*dst = append(*dst, r)
	}
	return rows.Err()
}

// QueueStatus is one background queue's backlog.
type QueueStatus struct {
	Name    string     `json:"name"`
	Depth   int        `json:"depth"`
	Claimed int        `json:"claimed"`
	Oldest  *time.Time `json:"oldest"`
	Retried int        `json:"retried"`
}

// queueTables lists each queue and the condition that marks a retried item
// (empty for none).
var queueTables = []struct{ name, table, retries string }{
	{"PDF processing", "pdf_work_queue", ""},
	{"Zotero import", "zotero_import_queue", ""},
	{"Reference import", "refimport_queue", ""},
	{"Enrichment", "enrichment_queue", ""},
	{"Discovery ranking", "discovery_ranking_queue", "attempts > 0"},
	{"Document payload", "document_payload_queue", ""},
	{"Document cleanup", "document_cleanup_queue", ""},
}

// GetQueueStatuses reads every queue's depth and oldest item.
func GetQueueStatuses() ([]QueueStatus, error) {
	out := make([]QueueStatus, 0, len(queueTables))
	for _, q := range queueTables {
		s := QueueStatus{Name: q.name}
		claimed := "COUNT(*) FILTER (WHERE claimed_at IS NOT NULL)"
		if q.table == "discovery_ranking_queue" {
			claimed = "0"
		}
		retried := "0"
		if q.retries != "" {
			retried = "COUNT(*) FILTER (WHERE " + q.retries + ")"
		}
		if err := DB.QueryRow(`SELECT COUNT(*), `+claimed+`, MIN(enqueued_at), `+retried+` FROM `+q.table).
			Scan(&s.Depth, &s.Claimed, &s.Oldest, &s.Retried); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// CostRow is spend for one key.
type CostRow struct {
	Key        string `json:"key"`
	CostMicros int64  `json:"cost_micros"`
	Tokens     int64  `json:"tokens"`
	Events     int    `json:"events"`
}

// CostMetrics is month-to-date AI spend and what it is per unit.
type CostMetrics struct {
	// Currency is the ISO code of every *_micros field; the handler sets it.
	Currency            string    `json:"currency"`
	MonthToDateMicros   int64     `json:"month_to_date_micros"`
	ProjectedMicros     int64     `json:"projected_micros"`
	PreviousMonthMicros int64     `json:"previous_month_micros"`
	BudgetMicros        int64     `json:"budget_micros"`
	MonthFraction       float64   `json:"month_fraction"`
	ActiveUsers30d      int       `json:"active_users_30d"`
	AnswersMTD          int       `json:"answers_mtd"`
	PerActiveUserMicros int64     `json:"per_active_user_micros"`
	PerAnswerMicros     int64     `json:"per_answer_micros"`
	ByOperation         []CostRow `json:"by_operation"`
	TopUsers            []CostRow `json:"top_users"`
}

// MonthlyBudgetEnv sets the deployment's monthly AI budget in the cost
// currency (AI_COST_CURRENCY), for the projection to be compared against.
// Unset means no budget is shown. AI_MONTHLY_BUDGET_USD is read as a fallback.
const (
	MonthlyBudgetEnv       = "AI_MONTHLY_BUDGET"
	legacyMonthlyBudgetEnv = "AI_MONTHLY_BUDGET_USD"
)

// GetCostMetrics computes month-to-date spend and the end-of-month projection
// (linear on elapsed time).
func GetCostMetrics(now time.Time) (*CostMetrics, error) {
	c := &CostMetrics{ByOperation: []CostRow{}, TopUsers: []CostRow{}}
	budget := os.Getenv(MonthlyBudgetEnv)
	if budget == "" {
		budget = os.Getenv(legacyMonthlyBudgetEnv)
	}
	if v, err := strconv.ParseFloat(budget, 64); err == nil && v > 0 {
		c.BudgetMicros = int64(v * 1e6)
	}
	if err := DB.QueryRow(`
		SELECT
			COALESCE(SUM(estimated_cost_micros) FILTER (WHERE created_at >= date_trunc('month', NOW())), 0),
			COALESCE(SUM(estimated_cost_micros) FILTER (WHERE created_at < date_trunc('month', NOW())), 0)
		FROM ai_usage_events WHERE created_at >= date_trunc('month', NOW()) - INTERVAL '1 month'
	`).Scan(&c.MonthToDateMicros, &c.PreviousMonthMicros); err != nil {
		return nil, err
	}
	n := now.UTC()
	start := time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	c.MonthFraction = n.Sub(start).Seconds() / end.Sub(start).Seconds()
	if c.MonthFraction > 0 {
		c.ProjectedMicros = int64(float64(c.MonthToDateMicros) / c.MonthFraction)
	}
	if err := DB.QueryRow(`
		SELECT (SELECT COUNT(DISTINCT user_id) FROM user_activity_days WHERE day > CURRENT_DATE - 30),
			(SELECT COUNT(*) FROM conversations WHERE created_at >= date_trunc('month', NOW()))
	`).Scan(&c.ActiveUsers30d, &c.AnswersMTD); err != nil {
		return nil, err
	}
	if c.ActiveUsers30d > 0 {
		c.PerActiveUserMicros = c.MonthToDateMicros / int64(c.ActiveUsers30d)
	}
	if c.AnswersMTD > 0 {
		var answerCost int64
		if err := DB.QueryRow(`
			SELECT COALESCE(SUM(estimated_cost_micros), 0) FROM ai_usage_events
			WHERE created_at >= date_trunc('month', NOW()) AND operation LIKE 'conversation%'
		`).Scan(&answerCost); err != nil {
			return nil, err
		}
		c.PerAnswerMicros = answerCost / int64(c.AnswersMTD)
	}
	for _, spec := range []struct {
		dst *[]CostRow
		col string
	}{{&c.ByOperation, "operation"}, {&c.TopUsers, "NULLIF(charged_user_id, '')"}} {
		rows, err := DB.Query(`
			SELECT COALESCE(` + spec.col + `, 'system'), SUM(estimated_cost_micros), SUM(total_tokens), COUNT(*)
			FROM ai_usage_events WHERE created_at >= date_trunc('month', NOW())
			GROUP BY 1 ORDER BY 2 DESC LIMIT 15`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r CostRow
			if err := rows.Scan(&r.Key, &r.CostMicros, &r.Tokens, &r.Events); err != nil {
				rows.Close()
				return nil, err
			}
			*spec.dst = append(*spec.dst, r)
		}
		rows.Close()
	}
	return c, nil
}

// StorageUserRow is one account's stored bytes against its limit.
type StorageUserRow struct {
	UserID     string `json:"user_id"`
	UsedBytes  int64  `json:"used_bytes"`
	LimitBytes int64  `json:"limit_bytes"`
}

// TopStorageUsers returns the accounts storing the most, with their limits:
// PDFs, the per-document record allowance and staged uploads. Notes,
// conversations and highlights, which the account's own meter adds, are left
// out of this ranking to keep it one pass over documents.
func TopStorageUsers(limit int) ([]StorageUserRow, error) {
	rows, err := DB.Query(`
		SELECT d.user_id, SUM(d.file_size_bytes) + COUNT(*) * $2::bigint
			+ COALESCE((SELECT SUM(size_bytes) FROM pending_uploads p WHERE p.user_id = d.user_id), 0),
			COALESCE(u.storage_limit_bytes, 0)
		FROM documents d LEFT JOIN users u ON u.user_id = d.user_id
		WHERE COALESCE(d.user_id, '') <> ''
		GROUP BY d.user_id, u.storage_limit_bytes ORDER BY 2 DESC LIMIT $1
	`, limit, DocumentRecordBytes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorageUserRow{}
	for rows.Next() {
		var r StorageUserRow
		if err := rows.Scan(&r.UserID, &r.UsedBytes, &r.LimitBytes); err != nil {
			return nil, err
		}
		if r.LimitBytes <= 0 {
			r.LimitBytes = defaultStorageLimitFor(r.UserID)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
