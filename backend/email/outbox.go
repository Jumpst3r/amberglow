package email

import (
	"context"
	"errors"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

const (
	pollEvery = 30 * time.Second
	batchSize = 20
	// lease is how long a claimed email is hidden from other replicas; it
	// only matters when a sender dies mid-send.
	lease = 10 * time.Minute
	// maxAttempts bounds retries: with the backoff below, about two days.
	maxAttempts = 12
	maxBackoff  = 6 * time.Hour
	// keepFor is how long sent and failed emails stay for diagnosis.
	keepFor = 30 * 24 * time.Hour
)

// worker drains the outbox. Fields are swapped out in tests.
type worker struct {
	sender Sender
	appURL string
	lookup userLookup
}

// Start sends queued emails until stop closes. Safe on every API replica:
// claiming is SKIP LOCKED, so each email goes out once.
func Start(stop <-chan struct{}) {
	w := &worker{sender: NewSenderFromEnv(), appURL: appURLFromEnv(), lookup: db.GetUserByID}
	wake := make(chan struct{}, 1)
	// An approval should not wait for the next poll to reach the person.
	db.OnEmailQueued = func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	logging.GoForever("email.Start", func() {
		tick := time.NewTicker(pollEvery)
		defer tick.Stop()
		lastPrune := time.Time{}
		for {
			w.drain(context.Background())
			if time.Since(lastPrune) > 24*time.Hour {
				if n, err := db.PruneEmailOutbox(keepFor); err != nil {
					logging.Errorf("email: pruning outbox: %v", err)
				} else if n > 0 {
					logging.Infof("email: pruned %d old outbox rows", n)
				}
				lastPrune = time.Now()
			}
			select {
			case <-tick.C:
			case <-wake:
			case <-stop:
				return
			}
		}
	})
}

// drain sends due emails until none are left or a claim fails.
func (w *worker) drain(ctx context.Context) {
	for {
		batch, err := db.ClaimDueEmails(batchSize, lease)
		if err != nil {
			logging.Ctx(ctx).Errorf("email: claiming outbox: %v", err)
			return
		}
		for _, e := range batch {
			w.deliver(ctx, e)
		}
		if len(batch) < batchSize {
			return
		}
	}
}

func (w *worker) deliver(ctx context.Context, e db.OutboxEmail) {
	msg, err := render(e, w.appURL, w.lookup)
	if errors.Is(err, errSkip) {
		logging.Ctx(ctx).Infof("email %d (%s to user %s): skipped, no longer applies", e.ID, e.Kind, logsafe.User(e.UserID))
		w.finish(e, db.FailEmail(e.ID, "skipped: no longer applies"))
		return
	}
	if err != nil {
		w.retry(e, 0, "render: "+err.Error())
		return
	}

	sendCtx, cancel := context.WithTimeout(ctx, time.Minute)
	err = w.sender.Send(sendCtx, msg)
	cancel()
	if err == nil {
		logging.Ctx(ctx).Infof("email %d (%s to user %s): sent", e.ID, e.Kind, logsafe.User(e.UserID))
		w.finish(e, db.MarkEmailSent(e.ID))
		return
	}
	var se *SendError
	if errors.As(err, &se) && se.Permanent {
		logging.Ctx(ctx).Errorf("email %d (%s to user %s): refused: %v", e.ID, e.Kind, logsafe.User(e.UserID), err)
		w.finish(e, db.FailEmail(e.ID, err.Error()))
		return
	}
	var after time.Duration
	if se != nil {
		after = se.RetryAfter
	}
	w.retry(e, after, err.Error())
}

// retry schedules another attempt with exponential backoff (1, 2, 4 ...
// minutes up to maxBackoff), or gives up after maxAttempts.
func (w *worker) retry(e db.OutboxEmail, after time.Duration, reason string) {
	if e.Attempts >= maxAttempts {
		logging.Errorf("email %d (%s to user %s): giving up after %d attempts: %s", e.ID, e.Kind, logsafe.User(e.UserID), e.Attempts, reason)
		w.finish(e, db.FailEmail(e.ID, reason))
		return
	}
	if after <= 0 {
		after = backoff(e.Attempts)
	}
	logging.Warnf("email %d (%s to user %s): attempt %d failed, retrying in %s: %s", e.ID, e.Kind, logsafe.User(e.UserID), e.Attempts, after, reason)
	w.finish(e, db.RetryEmailAfter(e.ID, after, reason))
}

func backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := time.Minute << (attempts - 1)
	if d <= 0 || d > maxBackoff {
		return maxBackoff
	}
	return d
}

func (w *worker) finish(e db.OutboxEmail, err error) {
	if err != nil {
		logging.Errorf("email %d: recording outcome: %v", e.ID, err)
	}
}
