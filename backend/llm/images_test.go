package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

func imageMessages() []Message {
	return []Message{
		{Role: "system", Content: "rules"},
		{Role: "user", Content: "What does it show?", Images: []Image{{ContentType: "image/png", Data: []byte("pixels"), Width: 640, Height: 320, Intro: "The image is Figure 1."}}},
	}
}

func TestMessageWithImages(t *testing.T) {
	b, err := json.Marshal(imageMessages())
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"role":"system","content":"rules"},{"role":"user","content":[{"type":"text","text":"What does it show?"},{"type":"text","text":"The image is Figure 1."},{"type":"image_url","image_url":{"url":"data:image/png;base64,cGl4ZWxz","detail":"high"}}]}]`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

// The credits held for a prompt count an image by its size in pixels.
func TestPromptEstimateCountsImages(t *testing.T) {
	with := chatRequest{Messages: imageMessages()}
	without := chatRequest{Messages: withoutImages(imageMessages())}
	extra := promptTokenEstimate(&with) - promptTokenEstimate(&without)
	if extra < 20*10*5/2 || extra > 1000 {
		t.Errorf("a 640x320 image adds %d tokens", extra)
	}
	if big := imageTokenEstimate(Image{Width: 20000, Height: 20000}); big > 6300 {
		t.Errorf("a huge image adds %d tokens", big)
	}
}

// imageServer refuses requests with images as refuse says, and answers the
// others; it returns whether each request had images.
func imageServer(t *testing.T, status int, refuse string) *[]bool {
	t.Helper()
	var mu sync.Mutex
	var seen []bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		images := strings.Contains(string(raw), "image_url")
		mu.Lock()
		seen = append(seen, images)
		mu.Unlock()
		if images {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, refuse)
			return
		}
		if strings.Contains(string(raw), "The image is Figure 1.") {
			t.Error("the image's intro was sent without the image")
		}
		if strings.Contains(string(raw), `"stream":true`) {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	t.Cleanup(srv.Close)
	chat, httpClient = testAPI(srv.URL), srv.Client()
	imagesRefused = sync.Map{}
	t.Cleanup(func() { imagesRefused = sync.Map{} })
	return &seen
}

func TestImagesRefused(t *testing.T) {
	complete := func(t *testing.T) string {
		out, _, err := chatCompletionWithDeployment(context.Background(), imageMessages(), "gpt-text")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	stream := func(t *testing.T) string {
		var b strings.Builder
		deltas, _ := chatCompletionStreamWithDeployment(context.Background(), imageMessages(), "gpt-text")
		for d := range deltas {
			if d.Err != nil {
				t.Fatal(d.Err)
			}
			b.WriteString(d.Content)
		}
		return b.String()
	}
	for name, ask := range map[string]func(*testing.T) string{"complete": complete, "stream": stream} {
		t.Run(name+" by a text-only model", func(t *testing.T) {
			seen := imageServer(t, http.StatusBadRequest, `{"error":{"message":"This model does not support image inputs"}}`)
			for range 2 {
				if got := ask(t); got != "ok" {
					t.Errorf("got %q", got)
				}
			}
			if want := []bool{true, false, false}; !slices.Equal(*seen, want) {
				t.Errorf("requests with images: %v, want %v: once refused, not sent again", *seen, want)
			}
		})
		t.Run(name+" for this image", func(t *testing.T) {
			seen := imageServer(t, http.StatusBadRequest, `{"error":{"code":"invalid_image","message":"could not read the image"}}`)
			ask(t)
			ask(t)
			if want := []bool{true, false, true, false}; !slices.Equal(*seen, want) {
				t.Errorf("requests with images: %v, want %v: another image may be fine", *seen, want)
			}
		})
	}
}
