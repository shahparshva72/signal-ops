package workspace

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
	"github.com/shahparshva72/signal-ops/apps/api/internal/signals"
)

func (h *Handler) sourceCipher() (cipher.AEAD, error) {
	block, err := aes.NewCipher(h.auth.Config.Key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func sourceContext(workspace, source, kind string) []byte {
	return []byte("signalops:source:" + workspace + ":" + source + ":" + kind)
}

func (h *Handler) createSource(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var input struct {
		Connection *mcpConnection `json:"connection"`
		Token      string         `json:"token"`
		Kind       string         `json:"kind"`
		Project    string         `json:"project"`
		Repository int64          `json:"repository_id"`
		Secret     string         `json:"secret"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	if input.Connection != nil && !mcpEnabled() {
		h.writeError(w, errMCPDisabled)
		return
	}
	if input.Connection != nil && input.Kind != "mcp" {
		respond.Error(w, 400, "mcp_config")
		return
	}
	input.Project = strings.TrimSpace(input.Project)
	if input.Kind == "mcp" && input.Secret == "" {
		input.Secret = hex.EncodeToString(randBytes()) + hex.EncodeToString(randBytes())
	}
	if _, ok := signals.Lookup(input.Kind); !ok || input.Repository <= 0 ||
		len(input.Project) == 0 || len(input.Project) > 120 || strings.IndexFunc(input.Project, unicode.IsControl) >= 0 ||
		len(input.Secret) < 24 || len(input.Secret) > 512 || strings.IndexFunc(input.Secret, unicode.IsSpace) >= 0 {
		respond.Error(w, 400, "invalid_source")
		return
	}
	ctx := r.Context()
	var id string
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if _, err := lockAndAuthorize(ctx, tx, m.WorkspaceID, m.UserID, permManageRepositories); err != nil {
			return err
		}
		if input.Kind == "mcp" {
			var full bool
			if err := tx.QueryRow(ctx, `SELECT count(*) >= (SELECT sources FROM mcp_policy WHERE singleton) FROM signal_sources WHERE workspace_id=$1 AND kind='mcp'`, m.WorkspaceID).Scan(&full); err != nil {
				return err
			}
			if full {
				return errMCPSources
			}
		}
		err := tx.QueryRow(ctx, `SELECT gen_random_uuid()::text FROM workspace_repositories
			WHERE workspace_id=$1 AND github_repository_id=$2 AND status='active' FOR UPDATE`,
			m.WorkspaceID, input.Repository).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRepositoryNotFound
		}
		if err != nil {
			return err
		}
		aead, err := h.sourceCipher()
		if err != nil {
			return err
		}
		secret := aead.Seal(nil, nil, []byte(input.Secret), sourceContext(m.WorkspaceID, id, input.Kind))
		tag, err := tx.Exec(ctx, `INSERT INTO signal_sources(id,workspace_id,repository_id,kind,project,secret)
			VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			id, m.WorkspaceID, input.Repository, input.Kind, input.Project, secret)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if input.Connection != nil {
			discovery := mcpRequest{Action: "discover", mcpSettings: mcpSettings{Connection: input.Connection, Token: input.Token}}
			if err := h.changeMCP(ctx, tx, m, id, discovery); err != nil {
				return err
			}
			if err := auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "mcp_discover", map[string]any{"source_id": id}); err != nil {
				return err
			}
		}
		return auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "source_added", map[string]any{"source_id": id, "kind": input.Kind})
	})
	if errors.Is(err, errConfig) {
		respond.Error(w, 400, "mcp_config")
	} else if errors.Is(err, pgx.ErrNoRows) {
		respond.Error(w, 409, "source_exists")
	} else if err != nil {
		h.writeError(w, err)
	} else {
		respond.JSON(w, 201, map[string]string{"id": id})
	}
}

func (h *Handler) deleteSource(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	id := chi.URLParam(r, "sourceID")
	if !uuidPattern.MatchString(id) {
		respond.Error(w, 404, "source_missing")
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if _, err := lockAndAuthorize(ctx, tx, m.WorkspaceID, m.UserID, permManageRepositories); err != nil {
			return err
		}
		var kind string
		if err := tx.QueryRow(ctx, "DELETE FROM signal_sources WHERE workspace_id=$1 AND id=$2 RETURNING kind", m.WorkspaceID, id).Scan(&kind); err != nil {
			return err
		}
		return auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "source_removed", map[string]any{"source_id": id, "kind": kind})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		respond.Error(w, 404, "source_missing")
	} else if err != nil {
		h.writeError(w, err)
	} else {
		respond.JSON(w, 200, map[string]string{"id": id})
	}
}

var errDeliveryAuth = errors.New("unauthorized delivery")
var errDeliveryData = errors.New("invalid delivery")

// Ingest authenticates the provider instead of a browser session. Only the
// source ID is supplied by the caller. Its mapping determines the tenant.
func (h *Handler) Ingest(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "sourceID")
	if !uuidPattern.MatchString(id) {
		respond.Error(w, 401, "invalid_delivery")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		respond.Error(w, 413, "invalid_delivery")
		return
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		var workspace, kind, project string
		var ciphertext []byte
		err := tx.QueryRow(ctx, `SELECT s.workspace_id::text,s.kind,s.project,s.secret
			FROM signal_sources s JOIN workspace_repositories r
			ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
			WHERE s.id=$1 AND r.status='active'`, id).Scan(&workspace, &kind, &project, &ciphertext)
		if err != nil {
			return err
		}
		aead, err := h.sourceCipher()
		if err != nil {
			return err
		}
		secret, err := aead.Open(nil, nil, ciphertext, sourceContext(workspace, id, kind))
		adapter, ok := signals.Lookup(kind)
		if err != nil || !ok || !adapter.Verify(r.Header, body, secret) {
			return errDeliveryAuth
		}
		events, err := adapter.Prepare(project, body)
		if err != nil {
			return errDeliveryData
		}
		// Use the same lock order as managed runs and manual incident edits.
		if err := tx.QueryRow(ctx, `SELECT id::text FROM workspaces WHERE id=$1 FOR UPDATE`, workspace).Scan(&workspace); err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT true FROM signal_sources s JOIN workspace_repositories r
 ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
 WHERE s.workspace_id=$1 AND s.id=$2 AND s.secret=$3 AND r.status='active' FOR SHARE OF s,r`, workspace, id, ciphertext).Scan(&active); err != nil {
			return err
		}
		for _, event := range events {
			if err := recordSignal(ctx, tx, workspace, id, event); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, errDeliveryAuth):
		respond.Error(w, 401, "invalid_delivery")
	case errors.Is(err, errDeliveryData):
		respond.Error(w, 400, "invalid_delivery")
	case err != nil:
		respond.Error(w, 503, "ingestion_unavailable")
	default:
		respond.JSON(w, 200, struct{}{})
	}
}

func recordSignal(ctx context.Context, tx pgx.Tx, workspace, source string, event signals.Event) error {
	var defaults sourceLabels
	if err := tx.QueryRow(ctx, `SELECT incident_defaults FROM signal_sources WHERE workspace_id=$1 AND id=$2`, workspace, source).Scan(&defaults); err != nil {
		return err
	}
	if event.Service == "" {
		event.Service = defaults.Service
	}
	if event.Environment == "" {
		event.Environment = defaults.Environment
	}
	if event.Release == "" {
		event.Release = defaults.Release
	}
	delivery := sha256.Sum256([]byte(event.ID))
	key := event.Fingerprint
	if event.Environment != "" {
		key += "\x00" + event.Environment
	}
	fingerprint := sha256.Sum256([]byte(key))
	at := time.Now().UTC()
	if event.Timestamp != "" {
		var err error
		reported, err := time.Parse(time.RFC3339Nano, event.Timestamp)
		if err != nil {
			return err
		}
		// A provider clock that runs ahead would make every later delivery look
		// stale, so the group could never reopen. Allow a little skew only.
		if !reported.After(at.Add(5 * time.Minute)) {
			at = reported
		}
	}
	var id, previous string
	err := tx.QueryRow(ctx, `WITH accepted AS (
 INSERT INTO signal_receipts(workspace_id,source_id,delivery) VALUES($1,$2,$3)
 ON CONFLICT DO NOTHING RETURNING workspace_id,source_id
 )
 INSERT INTO signals(workspace_id,source_id,fingerprint,title,severity,observed_at,metadata)
 SELECT workspace_id,source_id,$4,$5,$6,$7,$8 FROM accepted
 ON CONFLICT (source_id,fingerprint) DO UPDATE SET
 occurrences=signals.occurrences+1,last_seen=greatest(signals.last_seen,excluded.last_seen),
 observed_at=greatest(signals.observed_at,excluded.observed_at),
 title=CASE WHEN signals.observed_at>excluded.observed_at THEN signals.title ELSE excluded.title END,
 severity=CASE WHEN signals.observed_at>excluded.observed_at THEN signals.severity ELSE excluded.severity END,
 metadata=CASE WHEN signals.observed_at>excluded.observed_at THEN signals.metadata ELSE excluded.metadata END
 RETURNING id::text,coalesce(incident_id::text,'')`,
		workspace, source, delivery[:], hex.EncodeToString(fingerprint[:]), event.Title, event.Severity, at, metadataJSON(event)).Scan(&id, &previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return assignIncident(ctx, tx, workspace, id, previous, at, event)
}

type sourceLabels struct {
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Release     string `json:"release"`
}

func (h *Handler) sourceDefaults(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	id := chi.URLParam(r, "sourceID")
	if !uuidPattern.MatchString(id) {
		h.writeError(w, ErrInvalidRequest)
		return
	}
	var labels sourceLabels
	if !decodeBody(w, r, &labels) {
		return
	}
	for _, v := range []string{labels.Service, labels.Environment, labels.Release} {
		if len(v) > 128 || strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.TrimSpace(v) != v {
			h.writeError(w, ErrInvalidRequest)
			return
		}
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if _, err := lockAndAuthorize(ctx, tx, m.WorkspaceID, m.UserID, permManageRepositories); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE signal_sources SET incident_defaults=$3 WHERE workspace_id=$1 AND id=$2`, m.WorkspaceID, id, labels)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return &Error{404, "source_missing"}
		}
		return auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "incident_defaults", map[string]any{"source_id": id})
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, map[string]string{"id": id})
}
