package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

type issueRequest struct {
	Provider    string `json:"provider"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Destination string `json:"destination"`
	Key         string `json:"key"`
	Approved    bool   `json:"approved"`
}

var repoName = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

func (in issueRequest) valid() bool {
	if !in.Approved || strings.TrimSpace(in.Title) == "" || strings.ContainsAny(in.Title, "\r\n") || len(in.Title) > 512 || strings.TrimSpace(in.Body) == "" || len(in.Body) > 12000 {
		return false
	}
	switch in.Provider {
	case "github":
		return repoName.MatchString(in.Destination) && in.Key == ""
	case "linear":
		return uuidPattern.MatchString(in.Destination) && strings.TrimSpace(in.Key) != "" && len(in.Key) <= 512 && !strings.ContainsAny(in.Key, "\r\n")
	}
	return false
}

// Older rows may contain mixed-case Linear UUIDs. The workspace lock
// serializes the existence check and insert against other publishers.
const publicationScope = `workspace_id=$1 AND repository_id=$2 AND subject=$3 AND provider=$4
 AND (destination=$5 OR (provider='linear' AND lower(destination)=$5))`

type issueTarget struct {
	analysisJob
	subject, name string
	automation    []byte
	linearAll     bool
}

// Check live repository access before taking any database locks.
func (h *Handler) checkIssueAccess(ctx context.Context, j *issueTarget) (string, error) {
	err := h.service.store.db.QueryRow(ctx, `SELECT a.github_repository_id,a.installation_id,r.full_name,coalesce(i.incident_id,i.signal_id)::text
 FROM investigations i JOIN repository_analyses a ON a.id=i.analysis_id AND a.workspace_id=i.workspace_id
 JOIN workspace_repositories r ON r.workspace_id=i.workspace_id AND r.github_repository_id=a.github_repository_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.requested_by=$3 AND i.status='completed'
 AND r.status='active' AND r.github_installation_id=a.installation_id`, j.workspace, j.id, j.user).Scan(&j.repo, &j.installation, &j.name, &j.subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Error{404, "issue_missing"}
	}
	if err != nil {
		return "", err
	}
	token, err := h.auth.GitHubToken(ctx, j.user)
	if err != nil {
		return "", err
	}
	repos, err := h.auth.GitHub.Repositories(ctx, token, j.installation)
	if err != nil {
		return "", err
	}
	allowed := false
	for _, repo := range repos {
		if repo.ID == j.repo && repo.FullName == j.name {
			allowed = true
		}
	}
	if !allowed {
		return "", ErrRepositoryInaccessible
	}
	return token, nil
}

func (j issueTarget) authorizeIssue(ctx context.Context, tx pgx.Tx) error {
	if err := j.authorize(ctx, tx); err != nil {
		return err
	}
	var valid bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM investigations i JOIN signals s ON s.id=i.signal_id AND s.workspace_id=i.workspace_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.requested_by=$3 AND i.status='completed'
 AND coalesce(i.incident_id,i.signal_id)=$4 AND (i.incident_id IS NULL OR i.incident_id=s.incident_id))`, j.workspace, j.id, j.user, j.subject).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return &Error{409, "issue_missing"}
	}
	return nil
}

func (h *Handler) publishIssue(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var input issueRequest
	if !decodeBody(w, r, &input) {
		return
	}
	run := chi.URLParam(r, "runID")
	if !uuidPattern.MatchString(run) || !input.valid() {
		respond.Error(w, 400, "issue_invalid")
		return
	}
	ctx := r.Context()
	j := issueTarget{analysisJob: analysisJob{workspace: m.WorkspaceID, user: m.UserID, id: run}}
	link, status, err := h.sendIssue(ctx, j, input)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, status, map[string]string{"url": link})
}

func (h *Handler) sendIssue(ctx context.Context, j issueTarget, input issueRequest) (string, int, error) {
	db := h.service.store.db
	run := j.id
	token, err := h.checkIssueAccess(ctx, &j)
	if err != nil {
		return "", 0, err
	}
	if input.Provider == "github" && input.Destination != j.name {
		return "", 0, ErrRepositoryInaccessible
	}
	if input.Provider == "linear" {
		input.Destination = strings.ToLower(input.Destination)
	}
	var link string
	args := []any{j.workspace, j.repo, j.subject, input.Provider, input.Destination}
	// Commit a unique reservation before network I/O. Never automatically retry
	// a create whose provider may have accepted it before disconnecting.
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorizeIssue(ctx, tx); err != nil {
			return err
		}
		if j.automation != nil {
			var allowed bool
			err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_repositories r
 JOIN investigations i ON i.workspace_id=r.workspace_id
 JOIN signals e ON e.workspace_id=i.workspace_id AND e.id=i.signal_id AND e.incident_id=i.incident_id
 JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id AND s.repository_id=r.github_repository_id
 WHERE r.workspace_id=$1 AND r.github_repository_id=$2 AND r.watch_user=$3 AND r.investigation_settings=$4
 AND i.id=$5 AND i.automatic AND (s.kind='sentry' OR $6)
 AND (e.severity='critical' OR (r.watch_level='error' AND e.severity='error')))`, j.workspace, j.repo, j.user, j.automation, run, j.linearAll).Scan(&allowed)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrRepositoryInaccessible
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO issue_publications(workspace_id,repository_id,subject,provider,destination,requested_by,investigation_id)
 SELECT $1,$2,$3,$4,$5,$6,$7 WHERE NOT EXISTS (SELECT 1 FROM issue_publications WHERE `+publicationScope+`) ON CONFLICT DO NOTHING`, append(args, j.user, run)...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			err := tx.QueryRow(ctx, `SELECT coalesce(url,'') FROM issue_publications WHERE `+publicationScope+` AND requested_by=$6`, append(args, j.user)...).Scan(&link)
			if err != nil || link == "" {
				return &Error{409, "issue_reserved"}
			}
			return nil
		}
		return auditEvent(ctx, tx, j.workspace, j.user, "issue_requested", map[string]any{"provider": input.Provider, "run": run})
	})
	if err != nil {
		return "", 0, err
	}
	if link != "" {
		return link, 200, nil
	}
	link, rejected := input.create(ctx, h.auth.GitHub.HTTP, h.auth.GitHub.APIBase, token)
	if !rejected && link == "" {
		return "", 0, &Error{502, "issue_uncertain"}
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = pgx.BeginFunc(cleanup, db, func(tx pgx.Tx) error {
		// Match admission lock order before touching the reservation and audit FKs.
		// Record the external outcome even if the manager lost access in flight.
		if _, err := tx.Exec(cleanup, "SELECT id FROM workspaces WHERE id=$1 FOR UPDATE", j.workspace); err != nil {
			return err
		}
		// A merge may have moved the reservation to another incident, and removing
		// the source deletes the report, so match the run before the old subject.
		const mine = ` WHERE workspace_id=$1 AND repository_id=$2 AND provider=$4 AND destination=$5 AND url IS NULL
 AND (investigation_id=$6 OR (investigation_id IS NULL AND subject=$3))`
		action := "issue_published"
		query := `UPDATE issue_publications SET url=$7` + mine
		params := append(args, run)
		metadata := map[string]any{"provider": input.Provider, "run": run}
		if rejected {
			action = "issue_rejected"
			query = `DELETE FROM issue_publications` + mine
		} else {
			params = append(params, link)
		}
		tag, err := tx.Exec(cleanup, query, params...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return auditEvent(cleanup, tx, j.workspace, j.user, action, metadata)
	})
	if rejected {
		// A failed cleanup leaves the reservation; the next attempt reports it.
		return "", 0, &Error{422, "issue_rejected"}
	}
	if err != nil {
		// The ticket exists. Hand over its link even though it could not be saved;
		// the reservation stays and keeps blocking another create.
		slog.Error("published issue was not recorded", "workspace", j.workspace, "run", run, "provider", input.Provider)
	}
	return link, 201, nil
}

func (in issueRequest) create(ctx context.Context, client *http.Client, base, token string) (string, bool) {
	endpoint := base + "/repos/" + in.Destination + "/issues"
	auth := "Bearer " + token
	body := map[string]any{"title": in.Title, "body": in.Body}
	if in.Provider == "linear" {
		endpoint = "https://api.linear.app/graphql"
		auth = in.Key
		body = map[string]any{"query": `mutation Create($input: IssueCreateInput!) { issueCreate(input: $input) { success issue { url } } }`, "variables": map[string]any{"input": map[string]string{"teamId": in.Destination, "title": in.Title, "description": in.Body}}}
	}
	data, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return "", true
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	// The provider refused the request, for example 410 when a repository has
	// issues disabled. 408 may follow a request that was already processed.
	if res.StatusCode/100 == 4 && res.StatusCode != http.StatusRequestTimeout {
		return "", true
	}
	var result struct {
		Number int
		Errors []struct {
			Extensions struct {
				UserError bool `json:"userError"`
			}
		}
		Data struct {
			IssueCreate struct {
				Success bool
				Issue   struct{ URL string }
			}
		}
	}
	if res.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil {
		return "", false
	}
	if in.Provider == "github" && res.StatusCode == 201 && result.Number > 0 {
		return fmt.Sprintf("https://github.com/%s/issues/%d", in.Destination, result.Number), false
	}
	if in.Provider == "linear" {
		issue := result.Data.IssueCreate
		u, err := url.Parse(issue.Issue.URL)
		if issue.Success && len(result.Errors) == 0 && err == nil && u.Scheme == "https" && u.Host == "linear.app" && u.User == nil && strings.Contains(u.Path, "/issue/") {
			return u.String(), false
		}
		// Linear reports caller mistakes, such as an unknown team, with HTTP 200,
		// no data and errors marked userError. Nothing was created.
		refused := len(result.Errors) > 0 && !issue.Success && issue.Issue.URL == ""
		for _, e := range result.Errors {
			refused = refused && e.Extensions.UserError
		}
		return "", refused
	}
	return "", false
}

// A lost response leaves a reservation without a link. After checking the
// tracker, a manager with a report for the same subject may clear it. A request
// still in flight is too recent to clear.
func (h *Handler) releaseIssue(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var input struct {
		Provider    string `json:"provider"`
		Destination string `json:"destination"`
		Confirmed   bool   `json:"confirmed"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	run := chi.URLParam(r, "runID")
	if !uuidPattern.MatchString(run) || !input.Confirmed || input.Provider != "github" && input.Provider != "linear" || len(input.Destination) > 200 {
		respond.Error(w, 400, "issue_invalid")
		return
	}
	ctx := r.Context()
	if input.Provider == "linear" {
		input.Destination = strings.ToLower(input.Destination)
	}
	j := issueTarget{analysisJob: analysisJob{workspace: m.WorkspaceID, user: m.UserID, id: run}}
	if _, err := h.checkIssueAccess(ctx, &j); err != nil {
		h.writeError(w, err)
		return
	}
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if err := j.authorizeIssue(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM issue_publications WHERE `+publicationScope+`
 AND url IS NULL AND created_at < now() - interval '2 minutes'`, j.workspace, j.repo, j.subject, input.Provider, input.Destination)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return &Error{409, "issue_not_pending"}
		}
		return auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "issue_released", map[string]any{"provider": input.Provider, "run": run})
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, map[string]string{"id": run})
}
