// Package workerwake lets a deployment wake services that scale to zero, such
// as the ingestion worker and Qdrant, before work reaches them. Callers notify
// it whenever they enqueue work or are about to search. Without a deployment
// hook, where every service is always up, both calls do nothing.
package workerwake

// NotifyFunc and WarmQdrantFunc are set by a deployment from an init
// function; nil means there is nothing to wake.
var (
	NotifyFunc     func()
	WarmQdrantFunc func() <-chan struct{}
)

// Notify says work was just queued, so the services that do it can start
// waking. It never blocks.
func Notify() {
	if NotifyFunc != nil {
		NotifyFunc()
	}
}

// WarmQdrant says a search is coming. The returned channel closes once the
// index is known to be up; nothing has to wait on it.
func WarmQdrant() <-chan struct{} {
	if WarmQdrantFunc != nil {
		return WarmQdrantFunc()
	}
	return closed
}

var closed = func() chan struct{} { c := make(chan struct{}); close(c); return c }()
