package user

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/testdb"
)

var streamTestInit sync.Once

type sseEvent struct {
	name string
	data map[string]any
}

// openEventStream connects to the stream as userID and returns its events.
func openEventStream(t *testing.T, userID string) <-chan sseEvent {
	t.Helper()
	return openStreamAt(t, userID, "/events", eventsStreamHandler)
}

func openStreamAt(t *testing.T, userID, path string, h gin.HandlerFunc) <-chan sseEvent {
	t.Helper()
	gin.SetMode(gin.TestMode)
	g := gin.New()
	g.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: userID}); c.Next() })
	g.GET(path, h)
	srv := httptest.NewServer(g)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); srv.Close() })

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("opening stream: %v", err)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	out := make(chan sseEvent, 64)
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var name string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				var data map[string]any
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data)
				out <- sseEvent{name, data}
			}
		}
	}()
	return out
}

// next waits for the first event matching ok, skipping others.
func next(t *testing.T, events <-chan sseEvent, what string, ok func(sseEvent) bool) sseEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
			if ok(ev) {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func jobStage(ev sseEvent, jobID string) string {
	job, _ := ev.data["job"].(map[string]any)
	if job == nil || job["id"] != jobID {
		return ""
	}
	s, _ := job["stage"].(string)
	return s
}

func TestEventStreamCarriesJobStateAndInbox(t *testing.T) {
	initStreamTest(t)
	prevHook := db.OnInboxChanged
	db.OnInboxChanged = func(ids ...string) { jobevents.PublishTopic(jobevents.TopicNotifications, ids...) }
	t.Cleanup(func() { db.OnInboxChanged = prevHook })

	const userID = "events-stream@example.com"
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, $2) ON CONFLICT DO NOTHING`, userID, db.UserStatusApproved); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.DB.Exec(`DELETE FROM user_notifications WHERE user_id = $1`, userID)
		_, _ = db.DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, userID)
		_, _ = db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, userID)
	})

	events := openEventStream(t, userID)

	snap := next(t, events, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })
	if _, ok := snap.data["jobs"].([]any); !ok {
		t.Fatalf("snapshot has no job list: %v", snap.data)
	}
	if c, _ := snap.data["citation"].(map[string]any); c["status"] != "idle" {
		t.Fatalf("snapshot citation = %v, want idle", snap.data["citation"])
	}

	job := jobs.R.StartMulti("pdf", userID, map[string]any{"stage": "queued", "file_name": "paper.pdf"})
	if job == nil {
		t.Fatal("starting job")
	}
	created := next(t, events, "job created", func(e sseEvent) bool { return e.name == "job" && jobStage(e, job.ID()) == "queued" })
	if j := created.data["job"].(map[string]any); j["file_name"] != "paper.pdf" {
		t.Fatalf("job payload = %v", j)
	}
	// The pointer fields stay for older clients that predate the payload.
	if created.data["job_id"] != job.ID() || created.data["type"] != "pdf" {
		t.Fatalf("pointer fields missing: %v", created.data)
	}

	job.SetExtra("stage", "saving")
	next(t, events, "stage change", func(e sseEvent) bool { return jobStage(e, job.ID()) == "saving" })

	// Progress-only updates are throttled, but the last one always lands.
	for i := 1; i <= 5; i++ {
		job.SetProgress(i, 5, "working")
	}
	next(t, events, "trailing progress event", func(e sseEvent) bool {
		return e.name == "job" && e.data["job_id"] == job.ID() && jobStage(e, job.ID()) == "saving"
	})

	job.Complete("done")
	job.SetExtra("stage", "done")
	next(t, events, "done", func(e sseEvent) bool { return jobStage(e, job.ID()) == "done" })

	if err := db.NotifyUser(userID, db.NotifyAccountApproved, nil); err != nil {
		t.Fatalf("notifying: %v", err)
	}
	next(t, events, "inbox event", func(e sseEvent) bool { return e.name == "notifications" })
}

func TestEventStreamIgnoresOtherUsersEvents(t *testing.T) {
	initStreamTest(t)
	events := openEventStream(t, "watcher@example.com")
	next(t, events, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })

	jobevents.PublishTopic(jobevents.TopicNotifications, "someone-else@example.com")
	jobevents.PublishTopic(jobevents.TopicNotifications, "watcher@example.com")
	// The watcher's own event arrives; had the other user's been delivered it
	// would come first, since NOTIFYs are delivered in order.
	ev := next(t, events, "own event", func(e sseEvent) bool { return e.name != "ping" })
	if ev.name != "notifications" {
		t.Fatalf("got %q first", ev.name)
	}
}

func initStreamTest(t *testing.T) {
	t.Helper()
	requireTestDB(t)
	streamTestInit.Do(func() {
		os.Setenv("POSTGRES_URL", testdb.DSN(t))
		if jobs.R == nil {
			jobs.Init()
		}
		jobevents.Init()
	})
}

// One PublishTopic call reaches every recipient, each on their own stream.
func TestEventStreamTopicReachesEveryRecipient(t *testing.T) {
	initStreamTest(t)
	a := openEventStream(t, "topic-a@example.com")
	b := openEventStream(t, "topic-b@example.com")
	next(t, a, "snapshot a", func(e sseEvent) bool { return e.name == "snapshot" })
	next(t, b, "snapshot b", func(e sseEvent) bool { return e.name == "snapshot" })

	jobevents.PublishTopic(jobevents.TopicNotifications, "topic-a@example.com", "", "topic-b@example.com")
	for name, ev := range map[string]<-chan sseEvent{"a": a, "b": b} {
		got := next(t, ev, "inbox event "+name, func(e sseEvent) bool { return e.name != "ping" })
		if got.name != "notifications" || got.data["topic"] != "notifications" {
			t.Fatalf("%s got %q %v", name, got.name, got.data)
		}
	}
}

// The legacy /jobs/stream gets transitions but not throttled progress, since
// its clients re-read the whole job list on every event.
func TestLegacyJobStreamSkipsProgress(t *testing.T) {
	initStreamTest(t)
	const userID = "legacy-stream@example.com"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, userID) })
	legacy := openStreamAt(t, userID, "/jobs/stream", legacyJobsStreamHandler)
	current := openEventStream(t, userID)
	next(t, legacy, "legacy snapshot", func(e sseEvent) bool { return e.name == "snapshot" })
	next(t, current, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })

	job := jobs.R.StartMulti("pdf", userID, map[string]any{"stage": "queued", "file_name": "p.pdf"})
	if job == nil {
		t.Fatal("starting job")
	}
	next(t, legacy, "legacy created", func(e sseEvent) bool { return e.name == "job" && e.data["job_id"] == job.ID() })
	next(t, current, "created", func(e sseEvent) bool { return e.name == "job" && e.data["job_id"] == job.ID() })
	job.SetProgress(1, 5, "working")
	// Throttled, so it lands up to a second later, still at "queued".
	next(t, current, "progress on /events", func(e sseEvent) bool { return e.name == "job" && e.data["job_id"] == job.ID() })
	job.SetExtra("stage", "saving")
	// The first job event the legacy stream sees after the progress step is
	// the transition; had progress been delivered it would come first.
	got := next(t, legacy, "legacy transition", func(e sseEvent) bool { return e.name == "job" })
	if got.data["stage"] != "saving" {
		t.Fatalf("legacy stream got %v, want the saving transition", got.data)
	}
}

// A zotero import marked abandoned by bare SQL still reaches open streams.
func TestAbandonedZoteroJobReachesStream(t *testing.T) {
	initStreamTest(t)
	const userID = "abandon-stream@example.com"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, userID) })
	var jobID string
	if err := db.DB.QueryRow(`
		INSERT INTO jobs (user_id, type, status, extra, started_at, updated_at)
		VALUES ($1, 'zotero-import', 'running', '{}', NOW() - INTERVAL '1 hour', NOW() - INTERVAL '1 hour')
		RETURNING id`, userID).Scan(&jobID); err != nil {
		t.Fatalf("seeding job: %v", err)
	}
	events := openEventStream(t, userID)
	next(t, events, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })

	ids, err := db.MarkStaleZoteroJobsAsAbandoned(userID)
	if err != nil || len(ids) != 1 || ids[0] != jobID {
		t.Fatalf("abandoned = %v, %v; want [%s]", ids, err, jobID)
	}
	for _, id := range ids {
		jobevents.Publish(jobevents.Event{UserID: userID, JobID: id, Type: ZoteroImportJobType, Status: "abandoned"})
	}
	got := next(t, events, "abandoned event", func(e sseEvent) bool { return e.name == "job" && e.data["job_id"] == jobID })
	// rowToJob reads an abandoned row as failed, which ends the card.
	if j, _ := got.data["job"].(map[string]any); j == nil || j["stage"] != "failed" {
		t.Fatalf("job payload = %v", got.data)
	}
}

// An open stream checks its session again and ends once the session would
// no longer be let in: signed out everywhere, or past the token's expiry.
func TestEventStreamEndsWithTheSession(t *testing.T) {
	initStreamTest(t)
	prev := streamRecheckPeriod
	streamRecheckPeriod = 50 * time.Millisecond
	t.Cleanup(func() { streamRecheckPeriod = prev })

	const userID = "events-stream-session@example.com"
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, $2) ON CONFLICT DO NOTHING`, userID, db.UserStatusApproved); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, userID) })
	tv, err := db.GetTokenVersion(userID)
	if err != nil {
		t.Fatal(err)
	}

	// open serves the stream with the given claims and returns a channel that
	// closes when the server ends it.
	open := func(claims *middleware.UserClaims) <-chan struct{} {
		gin.SetMode(gin.TestMode)
		g := gin.New()
		g.Use(func(c *gin.Context) { c.Set("user", claims); c.Next() })
		g.GET("/events", eventsStreamHandler)
		srv := httptest.NewServer(g)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(func() { cancel(); srv.Close() })
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events", nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("opening stream: %v", err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer res.Body.Close()
			sc := bufio.NewScanner(res.Body)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
			}
		}()
		return done
	}
	ended := func(done <-chan struct{}, within time.Duration) bool {
		select {
		case <-done:
			return true
		case <-time.After(within):
			return false
		}
	}

	live := open(&middleware.UserClaims{Email: userID, TokenVersion: tv})
	if ended(live, 300*time.Millisecond) {
		t.Fatal("a stream on a current session ended")
	}
	expiring := &middleware.UserClaims{Email: userID, TokenVersion: tv}
	expiring.ExpiresAt = jwt.NewNumericDate(time.Now().Add(200 * time.Millisecond))
	if !ended(open(expiring), 3*time.Second) {
		t.Error("the stream outlived its session token")
	}
	if err := db.BumpTokenVersion(userID); err != nil {
		t.Fatal(err)
	}
	if !ended(live, 3*time.Second) {
		t.Error("the stream outlived a sign-out everywhere")
	}
}
