package admin

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/circuitbreaker"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

func registerMetricsRoutes(r *gin.RouterGroup) {
	r.GET("/attention", attentionHandler)
}

// Attention is what the console sidebar badges: things the admin should act
// on. Cheap enough to poll every minute.
type Attention struct {
	PendingUsers   int  `json:"pending_users"`
	OverdueUsers   int  `json:"overdue_users"`
	FailedJobs24h  int  `json:"failed_jobs_24h"`
	StalledQueues  int  `json:"stalled_queues"`
	OpenBreakers   int  `json:"open_breakers"`
	OverBudget     bool `json:"over_budget"`
	UsersOverQuota int  `json:"users_over_quota"`
	// CostCurrency is the ISO code of every cost the console shows.
	CostCurrency string `json:"cost_currency"`
}

// StalledQueueAfter is how old a queue's oldest item may be before it counts
// as stalled.
const StalledQueueAfter = 30 * time.Minute

func attentionHandler(c *gin.Context) {
	a, err := loadAttention()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("attention: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load attention summary"})
		return
	}
	c.JSON(http.StatusOK, a)
}

func loadAttention() (*Attention, error) {
	a := &Attention{}
	if err := db.DB.QueryRow(`
		SELECT COUNT(*) FILTER (WHERE status = 'pending'),
			COUNT(*) FILTER (WHERE status = 'pending' AND created_at < NOW() - make_interval(secs => $1)),
			(SELECT COUNT(*) FROM jobs WHERE status IN ('failed', 'abandoned') AND dismissed_at IS NULL AND updated_at > NOW() - INTERVAL '24 hours')
		FROM users
	`, SignupOverdueAfter.Seconds()).Scan(&a.PendingUsers, &a.OverdueUsers, &a.FailedJobs24h); err != nil {
		return nil, err
	}
	if !reviewsSignups() {
		a.OverdueUsers = 0
	}
	queues, err := db.GetQueueStatuses()
	if err != nil {
		return nil, err
	}
	for _, q := range queues {
		if q.Oldest != nil && time.Since(*q.Oldest) > StalledQueueAfter {
			a.StalledQueues++
		}
	}
	for _, b := range circuitbreaker.Snapshot() {
		if b.State != "closed" {
			a.OpenBreakers++
		}
	}
	cost, err := db.GetCostMetrics(time.Now())
	if err != nil {
		return nil, err
	}
	a.OverBudget = cost.BudgetMicros > 0 && cost.ProjectedMicros > cost.BudgetMicros
	a.CostCurrency = aiusage.CostCurrency()
	storage, err := db.TopStorageUsers(1000)
	if err != nil {
		return nil, err
	}
	for _, s := range storage {
		if s.LimitBytes > 0 && s.UsedBytes > s.LimitBytes {
			a.UsersOverQuota++
		}
	}
	return a, nil
}
