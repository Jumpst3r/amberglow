package user

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// storageUsageHandler reports what the signed-in reader is storing and what
// they are allowed to store. The sidebar meter reads it; so does anything that
// wants to say "you have room for about forty more papers" rather than only
// refusing the forty-first.
func storageUsageHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	usage, err := db.GetUserStorage(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user storageUsage: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read storage usage"})
		return
	}
	c.JSON(http.StatusOK, usage)
}

// aiCreditsHandler reports the signed-in reader's AI credits this month, in
// credits only: what they cost is for the admin console. An administrator,
// never limited, reads as having no limit.
func aiCreditsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	credits, err := db.GetAICreditsNow(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user aiCredits: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read AI credits"})
		return
	}
	if user.Role == "admin" {
		credits = db.AICredits{UsedCredits: credits.UsedCredits, ResetsAt: credits.ResetsAt}
	}
	c.JSON(http.StatusOK, credits)
}

// quotaFailClosedBytes is where an unanswerable quota check stops being
// tolerable. Below it, letting the write through costs a few megabytes of
// overshoot that the next upload re-checks. At or above it, a caller who can
// keep the quota query failing — or who simply arrives during an outage — can
// push arbitrarily much into storage with no limit in force at all, so the
// write is refused instead.
const quotaFailClosedBytes = 8 << 20 // 8 MB

// enforceStorageQuota refuses an ingest that would put the reader over their
// storage limit, writing the refusal to the response and returning false.
//
// incoming is the size of the file being taken in, or 0 when it is not known
// yet — a download that has not run. A zero only asks whether any room is
// left; the caller checks again with the real size once it has it.
//
// A usage lookup that fails lets a small ingest through, because losing a
// paper to a timed-out quota query would be the worse failure. A large one is
// refused: see quotaFailClosedBytes.
func enforceStorageQuota(c *gin.Context, userID string, incoming int64) bool {
	err := db.CheckStorageHeadroom(userID, incoming)
	if err == nil {
		return true
	}
	var limitErr *db.StorageLimitError
	if !errors.As(err, &limitErr) {
		logging.Ctx(c.Request.Context()).Errorf("user storage quota check for %s: %v", logsafe.User(userID), err)
		if incoming >= quotaFailClosedBytes {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "storage quota cannot be verified right now; try again shortly",
				"code":  "storage_quota_unavailable",
			})
			return false
		}
		return true
	}
	writeStorageLimitResponse(c, limitErr)
	return false
}

// writeStorageLimitResponse renders a refusal the UI can both show verbatim
// and read numbers off.
func writeStorageLimitResponse(c *gin.Context, limitErr *db.StorageLimitError) {
	c.JSON(http.StatusRequestEntityTooLarge, gin.H{
		"error":           limitErr.Error(),
		"code":            "storage_limit_exceeded",
		"used_bytes":      limitErr.Usage.UsedBytes,
		"limit_bytes":     limitErr.Usage.LimitBytes,
		"remaining_bytes": limitErr.Usage.RemainingBytes,
		"trash_bytes":     limitErr.Usage.TrashBytes,
	})
}
