package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/pdfinspect"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// The reader's "chat with this paper" sidebar. Unlike the per-paper answer in
// the conversation view, this does not go through retrieval: the paper's text
// is read out of the PDF and handed to the heavy model whole, and the reader
// talks to it turn by turn. The browser owns the transcript and sends it back
// with every turn, so nothing here is stored.

// paperChatMaxPages is how much of a paper the model is given. A paper up to
// this length goes in whole; a longer one (a thesis, a book) is cut to its
// first paperChatMaxPages pages, and the model and the reader are both told.
const paperChatMaxPages = 30

const (
	// paperChatMaxMessages bounds the transcript a client may send. Every turn
	// re-sends the paper, so an unbounded history is an unbounded bill.
	paperChatMaxMessages = 40
	// paperChatMaxMessageChars bounds one message. Generous enough for a pasted
	// passage or a long previous answer.
	paperChatMaxMessageChars = 16000
	paperChatTimeout         = 5 * time.Minute
	paperChatHeartbeat       = 20 * time.Second
)

const paperChatSystemPrompt = `You are a research assistant helping a reader understand one paper, which they have open beside this chat. The paper's text, extracted from its PDF, is below between <paper> tags. Each page starts with a "[Page N]" marker.

Answer from the paper. When you rely on a specific passage, say which page it is on, e.g. "(p. 4)". If the paper does not say something, say so plainly, and keep any general background you add clearly separate from what the paper claims. Text extraction can garble tables, equations and figure labels; when that matters to an answer, say so rather than guessing.

Write in Markdown. Use LaTeX between $...$ or $$...$$ for math. Be concise unless the reader asks for depth.`

type paperChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type paperChatRequest struct {
	Messages []paperChatMessage `json:"messages"`
}

// validatePaperChatMessages checks a client transcript: user and assistant
// turns only, alternating, starting and ending with the user.
func validatePaperChatMessages(msgs []paperChatMessage) error {
	if len(msgs) == 0 {
		return errors.New("messages are required")
	}
	if len(msgs) > paperChatMaxMessages {
		return fmt.Errorf("conversation is too long (max %d messages); start a new chat", paperChatMaxMessages)
	}
	for i, m := range msgs {
		want := "user"
		if i%2 == 1 {
			want = "assistant"
		}
		if m.Role != want {
			return errors.New("messages must alternate user and assistant, starting with user")
		}
		if strings.TrimSpace(m.Content) == "" {
			return errors.New("messages must not be empty")
		}
		if len(m.Content) > paperChatMaxMessageChars {
			return fmt.Errorf("message is too long (max %d characters)", paperChatMaxMessageChars)
		}
	}
	if msgs[len(msgs)-1].Role != "user" {
		return errors.New("the last message must be from the user")
	}
	return nil
}

// paperText is a paper's extracted text plus how much of it that covers.
type paperText struct {
	Text          string
	TotalPages    int
	IncludedPages int
}

func (p paperText) Truncated() bool { return p.IncludedPages < p.TotalPages }

// paperTextCache keeps the extracted text of recently chatted-about papers, so
// a follow-up turn does not download and parse the PDF again. Keyed by blob
// name and ETag: a replaced PDF misses instead of serving stale text.
var paperTextCache = struct {
	sync.Mutex
	entries map[string]paperText
	order   []string
}{entries: map[string]paperText{}}

const paperTextCacheSize = 32

func cachedPaperText(key string) (paperText, bool) {
	paperTextCache.Lock()
	defer paperTextCache.Unlock()
	p, ok := paperTextCache.entries[key]
	return p, ok
}

func storePaperText(key string, p paperText) {
	paperTextCache.Lock()
	defer paperTextCache.Unlock()
	if _, ok := paperTextCache.entries[key]; ok {
		return
	}
	if len(paperTextCache.order) >= paperTextCacheSize {
		oldest := paperTextCache.order[0]
		paperTextCache.order = paperTextCache.order[1:]
		delete(paperTextCache.entries, oldest)
	}
	paperTextCache.entries[key] = p
	paperTextCache.order = append(paperTextCache.order, key)
}

// loadPaperText returns the text of a document's PDF, capped at
// paperChatMaxPages pages. readerID is the account asking, whose turn the
// inspection takes on the worker.
func loadPaperText(ctx context.Context, docID, readerID string) (paperText, error) {
	blobName, err := db.GetDocumentBlobName(docID)
	if err != nil || blobName == "" {
		return paperText{}, errors.New("PDF not available")
	}
	obj, err := blob.Open(ctx, blobName)
	if err != nil || obj.Size() == 0 {
		return paperText{}, errors.New("PDF not available")
	}
	defer obj.Close()

	key := blobName + "|" + obj.ETag()
	if p, ok := cachedPaperText(key); ok {
		return p, nil
	}

	tmp, err := staging.CreateTemp("techno-rag-paperchat-*.pdf")
	if err != nil {
		return paperText{}, fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, obj); err != nil {
		tmp.Close()
		return paperText{}, fmt.Errorf("download PDF: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return paperText{}, fmt.Errorf("write temp file: %w", err)
	}

	// The ingestion worker parses the PDF; this process never runs a parser.
	inspected, err := pdfinspect.Inspect(ctx, tmp.Name(), paperChatMaxPages, pdfinspect.ForAccount(readerID))
	if err != nil {
		return paperText{}, err
	}
	if err := inspected.TextErr(); err != nil {
		return paperText{}, err
	}
	total := inspected.PageCount
	text, err := rag.FormatPagesText(inspected.Text)
	if err != nil {
		return paperText{}, err
	}
	included := total
	if total == 0 || total > paperChatMaxPages {
		included = paperChatMaxPages
	}
	if total == 0 {
		total = included
	}
	p := paperText{Text: text, TotalPages: total, IncludedPages: included}
	storePaperText(key, p)
	return p, nil
}

// buildPaperChatMessages assembles the model prompt: the instructions and the
// paper as the system turn, then the reader's transcript.
func buildPaperChatMessages(title string, paper paperText, history []paperChatMessage) []llm.Message {
	var sys strings.Builder
	sys.WriteString(paperChatSystemPrompt)
	sys.WriteString("\n\n")
	if title != "" {
		fmt.Fprintf(&sys, "Title: %s\n", title)
	}
	if paper.Truncated() {
		fmt.Fprintf(&sys, "Note: the paper has %d pages; only the first %d are included below. If a question needs a later page, tell the reader that part is not available to you.\n",
			paper.TotalPages, paper.IncludedPages)
	}
	sys.WriteString("<paper>\n")
	sys.WriteString(paper.Text)
	sys.WriteString("\n</paper>")

	msgs := make([]llm.Message, 0, len(history)+1)
	msgs = append(msgs, llm.Message{Role: "system", Content: sys.String()})
	for _, m := range history {
		msgs = append(msgs, llm.Message{Role: m.Role, Content: m.Content})
	}
	return msgs
}

// paperChatHandler streams one assistant turn over SSE.
//
// Events: "meta" {total_pages, included_pages, truncated} once the paper is
// loaded; "delta" {content} per token batch; "done" {}; "error" {message}.
func paperChatHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	docID := c.Param("id")

	if checkDocAccess(u.Email, docID) == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	var req paperChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if err := validatePaperChatMessages(req.Messages); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "streaming not supported"})
		return
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeaderNow()
	flusher.Flush()

	var mu sync.Mutex
	streamDone := false
	emit := func(event string, data any) {
		b, _ := json.Marshal(data)
		mu.Lock()
		defer mu.Unlock()
		if streamDone {
			return
		}
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}

	// Downloading and parsing the PDF, then the model's time to first token,
	// can leave the stream quiet long enough for a proxy to drop it; an SSE
	// comment keeps it open.
	stopHeartbeat := make(chan struct{})
	defer func() {
		mu.Lock()
		streamDone = true
		mu.Unlock()
		close(stopHeartbeat)
	}()
	go func() {
		defer logging.Recover(c.Request.Context(), "user.paperChatHandler")
		t := time.NewTicker(paperChatHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-c.Request.Context().Done():
				return
			case <-t.C:
				mu.Lock()
				if !streamDone {
					fmt.Fprint(c.Writer, ": ping\n\n")
					flusher.Flush()
				}
				mu.Unlock()
			}
		}
	}()

	ctx, cancel := context.WithTimeout(c.Request.Context(), paperChatTimeout)
	defer cancel()
	ctx = aiusage.WithAttribution(ctx, u.Email, "paper_chat_fulltext", docID)
	// The reader's questions and the owner's paper both reach the model, so
	// both accounts must have agreed before any of it is traced.
	ctx = tracing.WithContentConsent(ctx, db.TraceContentConsent(u.Email, doc.UserID), u.Email, doc.UserID)

	paper, err := loadPaperText(ctx, docID, u.Email)
	if err != nil {
		logging.Ctx(ctx).Errorf("paper chat: load text for %s: %v", docID, err)
		msg := "Could not read the text of this paper."
		if errors.Is(err, rag.ErrScannedPDF) {
			msg = "This PDF has no extractable text (it looks scanned), so it cannot be chatted with."
		}
		emit("error", gin.H{"message": msg})
		return
	}
	emit("meta", gin.H{
		"total_pages":    paper.TotalPages,
		"included_pages": paper.IncludedPages,
		"truncated":      paper.Truncated(),
	})

	messages := buildPaperChatMessages(doc.Description, paper, req.Messages)
	deltas, _ := llm.ChatCompletionStreamWithModel(ctx, messages, "heavy")
	// Leaving early (an error, a reader who closed the sidebar) must not strand
	// the stream goroutine on a full channel.
	defer func() {
		go func() {
			defer logging.Recover(ctx, "user.paperChatHandler")
			for range deltas {
			}
		}()
	}()
	for d := range deltas {
		if errors.Is(d.Err, aiusage.ErrAICreditsExhausted) {
			emit("error", middleware.AICreditsRefusalBody(d.Err))
			return
		}
		if errors.Is(d.Err, aiusage.ErrAICreditsUnavailable) {
			emit("error", middleware.AICreditsUnavailableBody())
			return
		}
		if d.Err != nil {
			logging.Ctx(ctx).Errorf("paper chat: stream for %s: %v", docID, d.Err)
			emit("error", gin.H{"message": "The model failed to answer. Please try again."})
			return
		}
		if d.Done {
			break
		}
		if d.Content != "" {
			emit("delta", gin.H{"content": d.Content})
		}
	}
	if ctx.Err() != nil {
		return
	}
	emit("done", gin.H{})
}
