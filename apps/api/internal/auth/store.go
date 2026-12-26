package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/oauth2"

	"github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

type Database interface {
	Begin(context.Context) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type Store struct {
	DB      Database
	OnLogin func(context.Context, pgx.Tx, User) error
}

type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Login    string `json:"login"`
	GitHubID int64  `json:"github_id"`
}

type Session struct {
	ID         string    `json:"id"`
	User       User      `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

func (s Store) saveAttempt(ctx context.Context, state, binding, verifier string) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO oauth_login_attempts (state_hash, browser_binding_hash, pkce_verifier_encrypted) VALUES ($1,$2,$3)`, hashToken(state), hashToken(binding), verifier)
	return err
}

func (s Store) consumeAttempt(ctx context.Context, state, binding string) (string, error) {
	var verifier string
	err := s.DB.QueryRow(ctx, `DELETE FROM oauth_login_attempts WHERE state_hash=$1 AND browser_binding_hash=$2 AND expires_at>now() RETURNING pkce_verifier_encrypted`, hashToken(state), hashToken(binding)).Scan(&verifier)
	return verifier, err
}

func audit(ctx context.Context, db Database, userID any, event string) error {
	_, err := db.Exec(ctx, `INSERT INTO auth_audit_events (user_id,event_type) VALUES ($1,$2)`, userID, event)
	return err
}

func (s Store) login(ctx context.Context, profile github.User, encryptedToken, sessionHash, previousHash string, c Config) (User, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, profile.ID); err != nil {
		return User{}, err
	}
	var user User
	err = tx.QueryRow(ctx, `SELECT user_id::text FROM auth_identities WHERE provider='github' AND provider_subject=$1`, profile.ID).Scan(&user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, profile.Name).Scan(&user.ID)
		if err != nil {
			return user, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO auth_identities (user_id,provider,provider_subject,provider_login) VALUES ($1,'github',$2,$3)`, user.ID, profile.ID, profile.Login)
	}
	if err != nil {
		return user, err
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id=$1 FOR UPDATE`, user.ID).Scan(&status); err != nil {
		return user, err
	}
	if status != "active" {
		return user, errAccessDenied
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET display_name=$2,updated_at=now(),last_login_at=now() WHERE id=$1`, user.ID, profile.Name); err != nil {
		return user, err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_identities SET provider_login=$2,updated_at=now() WHERE user_id=$1`, user.ID, profile.Login); err != nil {
		return user, err
	}
	user.Name = profile.Name
	user.Login = profile.Login
	user.GitHubID = profile.ID
	if s.OnLogin != nil {
		if err := s.OnLogin(ctx, tx, user); err != nil {
			return user, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO github_credentials (user_id,token_encrypted) VALUES ($1,$2) ON CONFLICT(user_id) DO UPDATE SET token_encrypted=excluded.token_encrypted,updated_at=now()`, user.ID, encryptedToken); err != nil {
		return user, err
	}
	if previousHash != "" {
		if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL`, previousHash); err != nil {
			return user, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sessions (user_id,token_hash,idle_expires_at,absolute_expires_at) VALUES ($1,$2,now()+make_interval(secs => $3),now()+make_interval(secs => $4))`, user.ID, sessionHash, c.IdleTTL.Seconds(), c.AbsoluteTTL.Seconds()); err != nil {
		return user, err
	}
	if err := audit(ctx, tx, user.ID, "login"); err != nil {
		return user, err
	}
	return user, tx.Commit(ctx)
}

func (s Store) session(ctx context.Context, hash string, idle time.Duration) (Session, error) {
	var session Session
	err := s.DB.QueryRow(ctx, `UPDATE sessions s SET last_seen_at=now(),idle_expires_at=LEAST(now()+make_interval(secs => $2),s.absolute_expires_at) FROM users u,auth_identities i WHERE s.token_hash=$1 AND s.user_id=u.id AND i.user_id=u.id AND u.status='active' AND s.revoked_at IS NULL AND s.idle_expires_at>now() AND s.absolute_expires_at>now() RETURNING s.id::text,u.id::text,u.display_name,i.provider_login,i.provider_subject`, hash, idle.Seconds()).Scan(&session.ID, &session.User.ID, &session.User.Name, &session.User.Login, &session.User.GitHubID)
	return session, err
}

func (s Store) sessions(ctx context.Context, userID, currentID string) ([]Session, error) {
	rows, err := s.DB.Query(ctx, `SELECT id::text,created_at,last_seen_at,LEAST(idle_expires_at,absolute_expires_at) FROM sessions WHERE user_id=$1 AND revoked_at IS NULL AND idle_expires_at>now() AND absolute_expires_at>now() ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Session, 0)
	for rows.Next() {
		var session Session
		if err := rows.Scan(&session.ID, &session.CreatedAt, &session.LastSeenAt, &session.ExpiresAt); err != nil {
			return nil, err
		}
		session.Current = session.ID == currentID
		result = append(result, session)
	}
	return result, rows.Err()
}

func (s Store) revoke(ctx context.Context, userID, sessionID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND ($2='' OR id::text=$2) AND revoked_at IS NULL`, userID, sessionID); err != nil {
		return err
	}
	if err := audit(ctx, tx, userID, "session_revoked"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s Store) githubToken(ctx context.Context, userID string, c Config, client *github.Client) (string, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var encrypted string
	if err := tx.QueryRow(ctx, `SELECT token_encrypted FROM github_credentials WHERE user_id=$1 FOR UPDATE`, userID).Scan(&encrypted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", github.ErrReauthorize
		}
		return "", err
	}
	plain, err := unseal(c.Key, "github-token", encrypted)
	if err != nil {
		return "", err
	}
	var previous oauth2.Token
	if err := json.Unmarshal([]byte(plain), &previous); err != nil {
		return "", err
	}
	if !previous.Valid() && previous.RefreshToken == "" {
		return "", github.ErrReauthorize
	}
	next, err := client.OAuth.TokenSource(client.OAuthContext(ctx), &previous).Token()
	if err != nil {
		var rejected *oauth2.RetrieveError
		if errors.As(err, &rejected) && (rejected.Response.StatusCode == 400 || rejected.Response.StatusCode == 401 || rejected.ErrorCode == "bad_refresh_token" || rejected.ErrorCode == "invalid_grant" || rejected.ErrorCode == "expired_token") {
			return "", github.ErrReauthorize
		}
		return "", fmt.Errorf("github token refresh unavailable: %w", github.ErrUnavailable)
	}
	if next.AccessToken != previous.AccessToken || next.RefreshToken != previous.RefreshToken || !next.Expiry.Equal(previous.Expiry) {
		data, err := json.Marshal(next)
		if err != nil {
			return "", err
		}
		value, err := seal(c.Key, "github-token", string(data))
		if err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE github_credentials SET token_encrypted=$2,updated_at=now() WHERE user_id=$1`, userID, value); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return next.AccessToken, nil
}

func (s Store) selections(ctx context.Context, userID string) (map[int64]bool, error) {
	rows, err := s.DB.Query(ctx, `SELECT github_repository_id FROM selected_repositories WHERE user_id=$1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

func (s Store) selectRepository(ctx context.Context, userID string, repo github.Repository) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO selected_repositories (user_id,github_repository_id,github_installation_id,full_name,private) VALUES ($1,$2,$3,$4,$5) ON CONFLICT(user_id,github_repository_id) DO UPDATE SET github_installation_id=excluded.github_installation_id,full_name=excluded.full_name,private=excluded.private`, userID, repo.ID, repo.InstallationID, repo.FullName, repo.Private); err != nil {
		return err
	}
	if err := audit(ctx, tx, userID, "repository_selected"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s Store) deselectRepository(ctx context.Context, userID string, repoID int64) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM selected_repositories WHERE user_id=$1 AND github_repository_id=$2`, userID, repoID)
	return err
}

func (s Store) Cleanup(ctx context.Context) error {
	for _, query := range []string{
		`DELETE FROM oauth_login_attempts WHERE state_hash IN (SELECT state_hash FROM oauth_login_attempts WHERE expires_at<now() LIMIT 1000)`,
		`DELETE FROM sessions WHERE id IN (SELECT id FROM sessions WHERE absolute_expires_at<now() OR idle_expires_at<now() OR revoked_at<now()-interval '1 day' LIMIT 1000)`,
		`DELETE FROM auth_audit_events WHERE id IN (SELECT id FROM auth_audit_events WHERE created_at<now()-interval '90 days' LIMIT 1000)`,
		`DELETE FROM github_webhook_deliveries WHERE delivery_id IN (SELECT delivery_id FROM github_webhook_deliveries WHERE received_at<now()-interval '90 days' LIMIT 1000)`,
	} {
		if _, err := s.DB.Exec(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
