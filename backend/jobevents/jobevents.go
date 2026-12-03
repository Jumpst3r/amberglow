// Package jobevents fans out per-user change notifications to subscribers in
// every process via Postgres LISTEN/NOTIFY. The API's SSE handler subscribes
// here and receives events emitted by any process, including the worker that
// drives the job state machine.
//
// Two kinds of event travel on the bus:
//
//   - job events (Topic empty): a job's status, stage or progress moved. The
//     SSE handler reads the job's current row and sends it whole, so clients
//     update in place instead of re-reading the job list.
//   - topic events (Topic set, e.g. TopicNotifications): something the user
//     sees changed; clients re-read that one thing.
//
// Payloads stay pointers (ids and a few short strings): pg_notify caps a
// payload at 8000 bytes, and the row is read fresh on delivery anyway.
package jobevents

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// TopicNotifications marks an event that says the user's notification inbox
// gained an entry.
const TopicNotifications = "notifications"

// TopicLibrary says the user's own document list changed: a paper they own,
// or one filed or linked in a collection they own, was added, removed or
// updated. TopicSharedLibrary says the same of a collection shared with them;
// CollectionID names the collection their membership is on. Both are sent by
// database triggers (migration 000099), not from Go, so every write path
// produces them.
const (
	TopicLibrary       = "library"
	TopicSharedLibrary = "shared-library"
)

// TopicDiscoveryPicks says a discovery ranking finished for the user, so the
// top picks the library shows may have changed.
const TopicDiscoveryPicks = "discovery-picks"

// TopicConversations says the user's conversation list gained an answer.
const TopicConversations = "conversations"

// Event describes a single change for one user. For a job event Stage tracks
// the per-job extra.stage value used by the frontend and Status the row-level
// status (running / failed / completed); either may be empty if the caller
// only changed one dimension.
type Event struct {
	UserID string `json:"user_id"`
	JobID  string `json:"job_id,omitempty"`
	Type   string `json:"type,omitempty"`
	Status string `json:"status,omitempty"`
	Stage  string `json:"stage,omitempty"`
	Topic  string `json:"topic,omitempty"`
	// CollectionID narrows a topic event to one collection (TopicSharedLibrary).
	CollectionID string `json:"collection_id,omitempty"`
	// Progress marks a throttled progress update (counts, messages) that
	// moved neither status nor stage. Only /events clients use those; the
	// legacy /jobs/stream skips them, since its clients re-read the whole
	// job list on every event.
	Progress bool `json:"progress,omitempty"`
}

const channelName = "job_events"

// Subscription is one SSE connection's view of the bus. Resync fires when
// events for it may have been lost (its buffer overflowed, or this process's
// LISTEN connection dropped and reconnected); the holder should send the
// client a fresh snapshot.
type Subscription struct {
	Events <-chan Event
	Resync <-chan struct{}

	events chan Event
	resync chan struct{}
}

var (
	mu          sync.RWMutex
	subscribers = map[string]map[*Subscription]struct{}{}
)

// Init starts listening for events published by any process. Without
// POSTGRES_URL only local subscribers exist and nothing is delivered.
func Init() {
	dsn := os.Getenv("POSTGRES_URL")
	if dsn == "" {
		logging.Warnf("[jobevents] POSTGRES_URL not set; listener disabled")
		return
	}
	listener := pq.NewListener(dsn, 5*time.Second, time.Minute, func(ev pq.ListenerEventType, err error) {
		if err != nil {
			logging.Errorf("[jobevents] listener event %d: %v", ev, err)
		}
		// NOTIFYs sent while the connection was down are gone for good, so
		// every open stream in this process has to catch up from scratch.
		if ev == pq.ListenerEventReconnected {
			resyncAll()
		}
	})
	if err := listener.Listen(channelName); err != nil {
		logging.Errorf("[jobevents] LISTEN %s: %v", channelName, err)
		return
	}
	logging.GoForever("jobevents.Init", func() {
		for n := range listener.Notify {
			if n == nil {
				// pq sends nil after a reconnect; the callback above has
				// already asked for a resync.
				continue
			}
			var e Event
			if err := json.Unmarshal([]byte(n.Extra), &e); err != nil {
				logging.Errorf("[jobevents] decode notify payload: %v", err)
				continue
			}
			fanout(e)
		}
	})
}

func fanout(e Event) {
	mu.RLock()
	set := subscribers[e.UserID]
	targets := make([]*Subscription, 0, len(set))
	for s := range set {
		targets = append(targets, s)
	}
	mu.RUnlock()
	for _, s := range targets {
		select {
		case s.events <- e:
		default:
			// Buffer full: this event is dropped, so the client is told to
			// take a snapshot instead of drifting out of date.
			s.requestResync()
		}
	}
}

func resyncAll() {
	mu.RLock()
	defer mu.RUnlock()
	for _, set := range subscribers {
		for s := range set {
			s.requestResync()
		}
	}
}

func (s *Subscription) requestResync() {
	select {
	case s.resync <- struct{}{}:
	default: // one already pending covers this
	}
}

// Publish broadcasts an event to every subscriber in every process. The
// emitting process receives its own NOTIFY back through its LISTEN
// connection, so there is no local fast path (which would deliver twice).
func Publish(e Event) {
	if e.UserID == "" || (e.JobID == "" && e.Topic == "") {
		return
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return
	}
	if db.DB == nil {
		return
	}
	if _, err := db.DB.Exec("SELECT pg_notify($1, $2)", channelName, string(payload)); err != nil {
		logging.Errorf("[jobevents] pg_notify: %v", err)
	}
}

// PublishTopic tells each user's open streams that the given topic changed,
// in one round trip however many users there are: it runs inside bulk loops
// (one activity per paper, each for every member of a shared collection).
func PublishTopic(topic string, userIDs ...string) {
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		if id != "" {
			ids = append(ids, id)
		}
	}
	if topic == "" || len(ids) == 0 || db.DB == nil {
		return
	}
	// Built with json_build_object so each payload decodes exactly like a
	// marshalled Event.
	if _, err := db.DB.Exec(
		`SELECT pg_notify($1, json_build_object('user_id', u, 'topic', $2::text)::text) FROM unnest($3::text[]) AS u`,
		channelName, topic, pq.Array(ids),
	); err != nil {
		logging.Errorf("[jobevents] pg_notify topic %s: %v", topic, err)
	}
}

// Subscribe registers a subscription for every event for the given user,
// plus an unsubscribe func the caller must invoke on exit.
func Subscribe(userID string) (*Subscription, func()) {
	s := &Subscription{
		events: make(chan Event, 32),
		resync: make(chan struct{}, 1),
	}
	s.Events = s.events
	s.Resync = s.resync
	mu.Lock()
	if subscribers[userID] == nil {
		subscribers[userID] = map[*Subscription]struct{}{}
	}
	subscribers[userID][s] = struct{}{}
	mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			mu.Lock()
			if set, ok := subscribers[userID]; ok {
				delete(set, s)
				if len(set) == 0 {
					delete(subscribers, userID)
				}
			}
			mu.Unlock()
			// The channel is left open: fanout may still hold this
			// subscription from a snapshot taken before the delete, and a send
			// on a closed channel would panic. The holder stops reading on its
			// own, and the buffered send never blocks.
		})
	}
	return s, unsubscribe
}
