package jobevents

import "testing"

func TestFanoutDeliversOnlyToThatUser(t *testing.T) {
	a, unsubA := Subscribe("a@example.com")
	defer unsubA()
	b, unsubB := Subscribe("b@example.com")
	defer unsubB()

	fanout(Event{UserID: "a@example.com", JobID: "j1"})

	select {
	case ev := <-a.Events:
		if ev.JobID != "j1" {
			t.Fatalf("got job %q, want j1", ev.JobID)
		}
	default:
		t.Fatal("subscriber a got nothing")
	}
	select {
	case ev := <-b.Events:
		t.Fatalf("subscriber b got someone else's event: %+v", ev)
	default:
	}
}

func TestOverflowAsksForResync(t *testing.T) {
	s, unsub := Subscribe("a@example.com")
	defer unsub()

	for i := 0; i < cap(s.events)+5; i++ {
		fanout(Event{UserID: "a@example.com", JobID: "j"})
	}
	select {
	case <-s.Resync:
	default:
		t.Fatal("a dropped event did not request a resync")
	}
}

func TestFanoutAfterUnsubscribeDoesNotPanic(t *testing.T) {
	_, unsub := Subscribe("a@example.com")
	unsub()
	unsub() // idempotent
	fanout(Event{UserID: "a@example.com", JobID: "j"})
}

func TestResyncAllReachesEverySubscriber(t *testing.T) {
	a, unsubA := Subscribe("a@example.com")
	defer unsubA()
	b, unsubB := Subscribe("b@example.com")
	defer unsubB()

	resyncAll()
	resyncAll() // coalesces into one pending resync

	for name, s := range map[string]*Subscription{"a": a, "b": b} {
		select {
		case <-s.Resync:
		default:
			t.Fatalf("subscriber %s got no resync", name)
		}
	}
}
