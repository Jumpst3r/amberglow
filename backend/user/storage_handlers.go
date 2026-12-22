package user

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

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
// storage limit or, adding newDocs documents, over their document cap,
// writing the refusal to the response and returning false.
//
// incoming is the size of the file being taken in, or 0 when it is not known
// yet — a download that has not run. A zero only asks whether any room is
// left; the caller checks again with the real size once it has it.
//
// A usage lookup that fails lets a small ingest through, because losing a
// paper to a timed-out quota query would be the worse failure. A large one is
// refused: see quotaFailClosedBytes.
func enforceStorageQuota(c *gin.Context, userID string, incoming int64, newDocs int) bool {
	err := db.CheckIngestHeadroom(userID, incoming, newDocs)
	if err == nil {
		return true
	}
	var limitErr *db.StorageLimitError
	if !errors.As(err, &limitErr) {
		logging.Ctx(c.Request.Context()).Errorf("user storage quota check for %s: %v", logsafe.User(userID), err)
		if incoming >= quotaFailClosedBytes {
			writeQuotaUnavailable(c)
			return false
		}
		return true
	}
	writeStorageLimitResponse(c, limitErr)
	return false
}

// enforceDocumentCap refuses, writing the response, when the reader's
// library already holds as many documents as they may keep. A usage read
// that fails is let through: the cap is enforced again on every row.
func enforceDocumentCap(c *gin.Context, userID string) bool {
	usage, err := db.GetUserStorage(userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user document cap check for %s: %v", logsafe.User(userID), err)
		return true
	}
	if usage.DocumentLimit > 0 && usage.StoredDocuments() >= usage.DocumentLimit {
		writeStorageLimitResponse(c, &db.StorageLimitError{Usage: *usage, Documents: true})
		return false
	}
	return true
}

// dataFits refuses, writing the storage-limit refusal, a write that grows
// what the reader keeps in the database (notes, highlights) by growth bytes
// when their account has no room for it. Shrinking always passes, and so
// does a write whose usage cannot be read: these writes are small.
func dataFits(c *gin.Context, userID string, growth int64) bool {
	err := db.CheckDataGrowth(userID, growth)
	var limitErr *db.StorageLimitError
	if errors.As(err, &limitErr) {
		writeStorageLimitResponse(c, limitErr)
		return false
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Warnf("storage check for %s: %v", logsafe.User(userID), err)
	}
	return true
}

func writeQuotaUnavailable(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"error": "Your storage limit couldn't be checked just now, so the file wasn't saved. Please try again in a moment.",
		"code":  "storage_quota_unavailable",
	})
}

// reserveIngest sets incoming bytes and newDocs documents aside against the
// reader's limits until the work is handed to an ingestion job (pass the key
// as rag.Metadata.StorageReservation) or released, so parallel imports
// cannot all fit into the same room (db.ReserveStorage). On refusal it has
// written the response and returns ok false. release is never nil. Call it
// only on paths that end without submitting a job: once a job has linked the
// reservation, the row lives as long as the job does, and releasing it would
// drop the bytes the job is still about to store.
//
// A reservation that cannot be written fails closed: unlike a lone check,
// there is nothing behind it to stop a burst.
func reserveIngest(c *gin.Context, userID string, incoming int64, newDocs int) (key string, release func(), ok bool) {
	key = "ingest:" + uuid.NewString()
	_, _ = db.PurgeStorageReservations()
	err := db.ReserveStorage(c.Request.Context(), db.Reservation{
		Key: key, UserID: userID, Bytes: incoming, Documents: newDocs, TTL: db.IngestReservationTTL,
	})
	if err != nil {
		var limitErr *db.StorageLimitError
		if errors.As(err, &limitErr) {
			writeStorageLimitResponse(c, limitErr)
		} else {
			logging.Ctx(c.Request.Context()).Errorf("user storage reservation for %s: %v", logsafe.User(userID), err)
			writeQuotaUnavailable(c)
		}
		return "", func() {}, false
	}
	return key, func() {
		if err := db.ReleaseStorageReservation(key); err != nil {
			logging.Ctx(c.Request.Context()).Warnf("release storage reservation: %v", err)
		}
	}, true
}

// writeStorageLimitResponse renders a refusal the UI can both show verbatim
// and read numbers off.
func writeStorageLimitResponse(c *gin.Context, limitErr *db.StorageLimitError) {
	c.JSON(http.StatusRequestEntityTooLarge, limitErr.ResponseBody())
}
