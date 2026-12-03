package db

import (
	"encoding/json"
	"testing"
)

func TestSecurityEventsRoundTripAndPrune(t *testing.T) {
	requireTestDB(t)
	const subject, actor = "u#sectest00001", "u#sectest00002"
	cleanup := func() {
		_, _ = DB.Exec(`DELETE FROM security_events WHERE subject_ref IN ($1, $2) OR actor_ref IN ($1, $2)`, subject, actor)
	}
	cleanup()
	t.Cleanup(cleanup)

	for _, e := range []SecurityEvent{
		{Event: "auth.signin", Outcome: "success", SubjectRef: subject, ActorRef: subject, Provider: "github", ClientIP: "198.51.100.23", RequestID: "r1"},
		{Event: "admin.user.suspend", Outcome: "success", SubjectRef: "u#someoneelse", ActorRef: actor, Detail: json.RawMessage(`{"k":1}`)},
	} {
		if err := InsertSecurityEvent(e); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	got, total, err := ListSecurityEvents(subject, 10, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 || len(got) != 1 || got[0].Provider != "github" || got[0].ClientIP != "198.51.100.23" || string(got[0].Detail) != "{}" {
		t.Fatalf("by subject: total=%d %+v", total, got)
	}
	// An admin's ref finds what the admin did to others.
	got, total, err = ListSecurityEvents(actor, 10, 0)
	if err != nil || total != 1 || got[0].Event != "admin.user.suspend" {
		t.Fatalf("by actor: total=%d err=%v %+v", total, err, got)
	}
	_, _ = DB.Exec(`DELETE FROM security_events WHERE subject_ref = 'u#someoneelse'`)

	if _, err := DB.Exec(`UPDATE security_events SET created_at = NOW() - INTERVAL '500 days' WHERE subject_ref = $1`, subject); err != nil {
		t.Fatal(err)
	}
	if n, err := PruneSecurityEvents(365); err != nil || n < 1 {
		t.Fatalf("prune: n=%d err=%v", n, err)
	}
	if _, total, _ := ListSecurityEvents(subject, 10, 0); total != 0 {
		t.Fatalf("prune left %d old event(s)", total)
	}
}
