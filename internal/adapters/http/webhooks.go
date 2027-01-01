package httpadapter

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

const (
	// WebhookPath is followed by a Media Source's secret.
	WebhookPath = "/api/webhooks/"

	maxWebhookBodyBytes    = 2 << 20
	maxWebhookMessageBytes = 256 << 10
	maxWebhookParts        = 10
	webhookReadTimeout     = 10 * time.Second
)

func (h *handlers) webhookAddress(w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64) {
	h.writeWebhookAddress(w, r, s, sourceID, h.Webhooks.Address)
}

func (h *handlers) replaceWebhookAddress(w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64) {
	h.writeWebhookAddress(w, r, s, sourceID, h.Webhooks.ReplaceAddress)
}

func (h *handlers) writeWebhookAddress(
	w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64, get func(ctx context.Context, userID, sourceID int64) (webhooks.Address, error),
) {
	address, err := get(r.Context(), s.UserID, sourceID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound)
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, address)
	}
}

// receiveWebhook answers a known address with success whatever it was sent, because Jellyfin logs the whole address after any error.
func (h *handlers) receiveWebhook(w http.ResponseWriter, r *http.Request) {
	connection := http.NewResponseController(w)
	_ = connection.SetReadDeadline(time.Now().Add(webhookReadTimeout))
	source, err := h.Webhooks.Find(r.Context(), r.PathValue("secret"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	message := readWebhookMessage(w, r)
	w.WriteHeader(http.StatusNoContent)
	_ = connection.Flush()
	h.Webhooks.Receive(source, message)
}

// readWebhookMessage returns nil when there is no message. Plex sends its own in one part of a form, with an image in another.
func readWebhookMessage(w http.ResponseWriter, r *http.Request) []byte {
	body := http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)
	// A server that can't send its whole body can take that for a failure.
	defer func() { _, _ = io.Copy(io.Discard, body) }()
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return readLimited(body)
	}
	form := multipart.NewReader(body, params["boundary"])
	for range maxWebhookParts {
		part, err := form.NextPart()
		if err != nil {
			return nil
		}
		if part.FormName() == "payload" {
			return readLimited(part)
		}
	}
	return nil
}

// readLimited cuts a longer message short, which makes it unreadable.
func readLimited(r io.Reader) []byte {
	message, err := io.ReadAll(io.LimitReader(r, maxWebhookMessageBytes))
	if err != nil {
		return nil
	}
	return message
}
