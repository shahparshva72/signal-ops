package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"

	"github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func (h *Handler) webhook(w http.ResponseWriter, r *http.Request) {
	if !h.Config.Enabled() {
		fail(w, 503, "authentication_not_configured")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		fail(w, 400, "invalid_webhook")
		return
	}
	mac := hmac.New(sha256.New, []byte(h.Config.WebhookSecret))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		fail(w, 401, "invalid_signature")
		return
	}
	event := github.Event{Name: r.Header.Get("X-GitHub-Event")}
	if json.Unmarshal(body, &event) != nil {
		fail(w, 400, "invalid_webhook")
		return
	}
	delivery := r.Header.Get("X-GitHub-Delivery")
	if len(delivery) != 36 {
		fail(w, 400, "invalid_delivery")
		return
	}
	tx, err := h.Store.DB.Begin(r.Context())
	if err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	inserted, err := tx.Exec(r.Context(), `INSERT INTO github_webhook_deliveries (delivery_id) VALUES ($1) ON CONFLICT DO NOTHING`, delivery)
	if err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	if inserted.RowsAffected() == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch event.Name {
	case "github_app_authorization":
		if event.Action == "revoked" && event.SenderID > 0 {
			_, err = tx.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE user_id IN (SELECT user_id FROM auth_identities WHERE provider='github' AND provider_subject=$1)`, event.SenderID)
			if err == nil {
				_, err = tx.Exec(r.Context(), `DELETE FROM github_credentials WHERE user_id IN (SELECT user_id FROM auth_identities WHERE provider='github' AND provider_subject=$1)`, event.SenderID)
			}
		}
	case "installation":
		if (event.Action == "deleted" || event.Action == "suspend") && event.InstallationID > 0 {
			_, err = tx.Exec(r.Context(), `DELETE FROM selected_repositories WHERE github_installation_id=$1`, event.InstallationID)
		}
	case "installation_repositories":
		if event.InstallationID > 0 && len(event.RemovedRepositoryIDs) > 0 {
			_, err = tx.Exec(r.Context(), `DELETE FROM selected_repositories WHERE github_installation_id=$1 AND github_repository_id=ANY($2)`, event.InstallationID, event.RemovedRepositoryIDs)
		}
	}
	if err == nil && h.OnWebhook != nil {
		err = h.OnWebhook(r.Context(), tx, event)
	}
	if err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
