package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// pipelineTimeout bounds a streamed answer, which does not stop with its
// request. A self-critique answer is the slowest path and finishes in well
// under this.
const pipelineTimeout = 10 * time.Minute

// warmingNotice is how long the Qdrant wake-up probe may go unanswered before
// the reader is told the search index is starting.
const warmingNotice = 1500 * time.Millisecond

// runningConv is a streamed answer still being generated.
type runningConv struct {
	owner  string
	cancel context.CancelFunc
	// researchStop is closed (once) when the reader asks for the answer
	// now: research stops and the answer is written from what it found.
	researchStop chan struct{}
	stopOnce     sync.Once
}

// running maps a conversation id to its in-flight pipeline on this replica.
var running sync.Map

// registerRunning records a pipeline as running and returns the channel
// that closes when its reader asks for the answer now.
func registerRunning(id, owner string, cancel context.CancelFunc) <-chan struct{} {
	rc := &runningConv{owner: owner, cancel: cancel, researchStop: make(chan struct{})}
	running.Store(id, rc)
	return rc.researchStop
}

func unregisterRunning(id string) { running.Delete(id) }

// cancelRunning stops the pipeline for id if owner started it. It reports
// whether there was one to stop.
func cancelRunning(id, owner string) bool {
	v, ok := running.Load(id)
	if !ok {
		return false
	}
	rc := v.(*runningConv)
	if rc.owner != owner {
		return false
	}
	rc.cancel()
	return true
}

// answerNowRunning ends research for id, if owner started it, so the answer
// is written from what was gathered. It reports whether there was a pipeline
// to tell; one past research (or never researching) ignores it.
func answerNowRunning(id, owner string) bool {
	v, ok := running.Load(id)
	if !ok {
		return false
	}
	rc := v.(*runningConv)
	if rc.owner != owner {
		return false
	}
	rc.stopOnce.Do(func() { close(rc.researchStop) })
	return true
}

// answerNowHandler is the Answer now button, shown while research runs.
func answerNowHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	if !answerNowRunning(c.Param("id"), user.Email) {
		c.Status(http.StatusNotFound)
		return
	}
	c.Status(http.StatusNoContent)
}

// cancelHandler is the Stop button. A streamed answer keeps running when its
// connection drops (so leaving the page does not lose it), so closing the
// request stops nothing: Stop asks here.
func cancelHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	if !cancelRunning(c.Param("id"), user.Email) {
		// Already finished, never started, or running on another replica.
		c.Status(http.StatusNotFound)
		return
	}
	c.Status(http.StatusNoContent)
}

// stageTimer records how long each pipeline stage ran, from the "stage"
// events the pipeline emits, plus the time to the first visible answer text.
// Callers serialize observe (it runs under the emit mutex).
type stageTimer struct {
	start     time.Time
	began     map[string]time.Time
	rerun     map[string]time.Time
	durations map[string]int64
	firstText int64
	// firstVerified is when the first verified part was shown.
	firstVerified int64
}

// offsets returns when each stage began, in ms from the start of the
// request, so a breakdown can be drawn as a waterfall (some stages, such as
// "warming", overlap others). Only finished stages are included.
func (t *stageTimer) offsets() map[string]int64 {
	out := make(map[string]int64, len(t.durations))
	for k := range t.durations {
		out[k] = t.began[k].Sub(t.start).Milliseconds()
	}
	return out
}

func newStageTimer() *stageTimer {
	return &stageTimer{start: time.Now(), began: map[string]time.Time{}, rerun: map[string]time.Time{}, durations: map[string]int64{}}
}

func (t *stageTimer) observe(ev SSEEvent) {
	switch ev.Event {
	case "stage":
		var d struct {
			Stage  string `json:"stage"`
			Status string `json:"status"`
		}
		if json.Unmarshal([]byte(ev.Data), &d) != nil || d.Stage == "" {
			return
		}
		switch d.Status {
		case "running":
			// Self-critique re-sends "running" per iteration; keep the first.
			// A stage that already finished and starts again (research's
			// final ranking re-runs "rerank") adds its second run instead.
			if _, done := t.durations[d.Stage]; done {
				t.rerun[d.Stage] = time.Now()
			} else if _, ok := t.began[d.Stage]; !ok {
				t.began[d.Stage] = time.Now()
			}
		case "done":
			if b, ok := t.rerun[d.Stage]; ok {
				delete(t.rerun, d.Stage)
				t.durations[d.Stage] += time.Since(b).Milliseconds()
			} else if b, ok := t.began[d.Stage]; ok {
				t.durations[d.Stage] = time.Since(b).Milliseconds()
			}
		}
	case "tldr_pending", "part_pending", "tldr", "markdown_delta":
		// The first answer text on screen, provisional or verified.
		if t.firstText == 0 {
			t.firstText = time.Since(t.start).Milliseconds()
		}
		// The first verified text, which is what first_text measured before
		// answers were shown as they are written.
		if ev.Event == "markdown_delta" && t.firstVerified == 0 {
			t.firstVerified = time.Since(t.start).Milliseconds()
		}
	}
}

// summary returns the stage durations plus "first_text", "first_verified"
// and "total", in ms.
func (t *stageTimer) summary() map[string]int64 {
	out := make(map[string]int64, len(t.durations)+2)
	for k, v := range t.durations {
		out[k] = v
	}
	if t.firstText > 0 {
		out["first_text"] = t.firstText
	}
	if t.firstVerified > 0 {
		out["first_verified"] = t.firstVerified
	}
	out["total"] = time.Since(t.start).Milliseconds()
	return out
}

// String renders the summary for a log line: "rewrite=812 search=430 …".
func (t *stageTimer) String() string {
	sum := t.summary()
	keys := make([]string, 0, len(sum))
	for k := range sum {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, sum[k])
	}
	return strings.Join(parts, " ")
}
