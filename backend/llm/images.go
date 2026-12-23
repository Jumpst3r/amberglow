package llm

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Image is a picture sent with a message, after its text.
type Image struct {
	ContentType   string // "image/png" or "image/jpeg"
	Data          []byte
	Width, Height int
	// Intro is text sent just before the image, and only with it: a model
	// that takes no images is sent the message without either, so what the
	// prompt says about seeing the image belongs here.
	Intro string
}

type contentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *contentImage `json:"image_url,omitempty"`
}

type contentImage struct {
	URL    string `json:"url"`
	Detail string `json:"detail"`
}

// MarshalJSON writes the content as plain text, or as text and image parts
// when the message has images.
func (m Message) MarshalJSON() ([]byte, error) {
	type wire struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	if len(m.Images) == 0 {
		return json.Marshal(wire{m.Role, m.Content})
	}
	parts := []contentPart{{Type: "text", Text: m.Content}}
	for _, img := range m.Images {
		if img.Intro != "" {
			parts = append(parts, contentPart{Type: "text", Text: img.Intro})
		}
		parts = append(parts, contentPart{Type: "image_url", ImageURL: &contentImage{
			URL: "data:" + img.ContentType + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
			// The print in a figure is small: axis labels, legends.
			Detail: "high",
		}})
	}
	return json.Marshal(wire{m.Role, parts})
}

func hasImages(messages []Message) bool {
	for _, m := range messages {
		if len(m.Images) > 0 {
			return true
		}
	}
	return false
}

// withoutImages is messages as text alone. messages is not modified.
func withoutImages(messages []Message) []Message {
	if !hasImages(messages) {
		return messages
	}
	out := append([]Message(nil), messages...)
	for i := range out {
		out[i].Images = nil
	}
	return out
}

// imageTokenEstimate bounds what an image adds to a prompt. Models bill
// images by 32-pixel patches, at up to about 2.5 tokens a patch, and scale
// down one of more than some 2,500 patches.
func imageTokenEstimate(img Image) int64 {
	patches := ((img.Width + 31) / 32) * ((img.Height + 31) / 32)
	if patches <= 0 || patches > 2500 {
		patches = 2500
	}
	return int64(patches*5/2) + int64(len(img.Intro)/3) + 16
}

// imagesRefused holds the deployments that said they take no images: they
// are sent text alone from then on.
var imagesRefused sync.Map

func takesImages(deployment string) bool {
	_, refused := imagesRefused.Load(deployment)
	return !refused
}

// TakesImages reports whether images can be sent to a model tier ("light" or
// "heavy"): true until its deployment has refused one.
func TakesImages(model string) bool { return takesImages(DeploymentName(model)) }

// imagesRejected reports whether an error status can be a refusal of a
// request's images, worth sending again without them. APIs word it in many
// ways, and with many statuses, so a client error counts whatever it says;
// one that is not about the images fails again without them.
func imagesRejected(status int, body []byte) bool {
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return true
	case http.StatusInternalServerError, http.StatusNotImplemented:
		return refusesImages(body)
	}
	return false
}

// refusesImages reports whether an error speaks of images as such.
func refusesImages(body []byte) bool {
	s := strings.ToLower(string(body))
	for _, word := range []string{"image", "multimodal", "multi-modal", "vision"} {
		if strings.Contains(s, word) {
			return true
		}
	}
	return false
}

// markImagesRefused remembers a deployment whose refusal speaks of images,
// and logs it once. A request too large, or an image that could not be read,
// says nothing about the next one.
func markImagesRefused(deployment string, status int, body []byte) {
	if status == http.StatusRequestEntityTooLarge || !refusesImages(body) {
		return
	}
	s := strings.ToLower(string(body))
	for _, one := range []string{"invalid_image", "image_parse", "parse image", "decode image", "download image", "invalid base64", "too large"} {
		if strings.Contains(s, one) {
			return
		}
	}
	if _, seen := imagesRefused.LoadOrStore(deployment, struct{}{}); seen {
		return
	}
	logging.Warnf("LLM: deployment %s takes no images (api %s); sending it text alone from now on: %.300s", deployment, chat.Name, body)
}
