package reqmetrics

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/ext"
)

// Outbound calls are logged only while something reads the log.
func TestEmitOnlyWithAnalytics(t *testing.T) {
	prev := ext.RecordAnalytics
	t.Cleanup(func() { ext.RecordAnalytics = prev })
	ext.RecordAnalytics = false
	before := dropped.Load()
	for i := 0; i < cap(ch)+10; i++ {
		emit(record{api: "gate-test"})
	}
	if dropped.Load() != before || len(ch) != 0 {
		t.Errorf("emitted with analytics off: queued %d, dropped %d", len(ch), dropped.Load()-before)
	}
}
