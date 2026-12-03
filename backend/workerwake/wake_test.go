package workerwake

import "testing"

func TestNothingToWakeByDefault(t *testing.T) {
	Notify() // must not panic or block
	select {
	case <-WarmQdrant():
	default:
		t.Error("WarmQdrant without a deployment hook should be already done")
	}
}
