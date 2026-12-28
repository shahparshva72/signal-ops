package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/signals"
	"github.com/shahparshva72/signal-ops/tools"
)

var validTool = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

// Standard trust-store variables that package managers and runtimes read.
const trustVariables = `['SSL_CERT_FILE', 'REQUESTS_CA_BUNDLE', 'CURL_CA_BUNDLE', 'PIP_CERT', 'NODE_EXTRA_CA_CERTS']`

type mcpRun struct {
	id, ws, source, actor, action string
	evidence                      *liveEvidence
}

// Jobs are claimed atomically across API replicas. No transaction spans Sprite I/O.
func (h *Handler) RunMCP(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := h.processMCP(ctx); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				slog.Error("MCP worker failed")
			}
		}
	}
}

func (h *Handler) processMCP(ctx context.Context) error {
	db := h.service.store.db
	if !mcpEnabled() {
		_, err := db.Exec(ctx, `UPDATE mcp_runs SET status='failed', failure='mcp_disabled',finished_at=now()
 WHERE (status='queued' AND created_at<now()-interval '15 minutes') OR (status='running' AND started_at<now()-interval '7 minutes')`)
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE mcp_runs SET status='failed',failure='interrupted',finished_at=now()
 WHERE status='running' AND started_at<now()-interval '7 minutes'`); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `WITH due AS (
 SELECT b.source_id FROM mcp_bindings b JOIN signal_sources s ON s.id=b.source_id
 JOIN workspace_repositories r ON r.workspace_id=b.workspace_id AND r.github_repository_id=s.repository_id
 JOIN workspace_members m ON m.workspace_id=b.workspace_id AND m.user_id=b.manager_id
 JOIN users u ON u.id=m.user_id
 WHERE b.next_run<=now() AND r.status='active' AND m.role IN ('admin','owner') AND u.status='active'
 ORDER BY b.next_run LIMIT 32 FOR UPDATE OF b SKIP LOCKED
 ), moved AS (UPDATE mcp_bindings b SET next_run=now()+b.interval_minutes*interval '1 minute' FROM due
 WHERE b.source_id=due.source_id RETURNING b.workspace_id,b.source_id,b.manager_id)
 INSERT INTO mcp_runs(workspace_id,source_id,actor_id,action)
 SELECT workspace_id,source_id,manager_id,'scheduled' FROM moved ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	var j mcpRun
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT singleton FROM mcp_policy WHERE singleton FOR UPDATE"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE mcp_runs SET status='running',started_at=now() WHERE id=(
 SELECT q.id FROM mcp_runs q WHERE q.status='queued' AND NOT EXISTS(SELECT 1 FROM mcp_runs a WHERE a.workspace_id=q.workspace_id AND a.status='running') ORDER BY q.created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
 RETURNING id::text,workspace_id::text,source_id::text,coalesce(actor_id::text,''),action`).Scan(&j.id, &j.ws, &j.source, &j.actor, &j.action)
	})
	if err != nil {
		return err
	}
	run, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	failure := h.executeMCP(run, j)
	if failure == "" {
		return nil
	}
	if run.Err() != nil {
		failure = "interrupted"
	}
	cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	_, err = db.Exec(cleanup, `UPDATE mcp_runs SET status='failed',failure=$3,finished_at=now() WHERE workspace_id=$1 AND id=$2 AND status='running'`, j.ws, j.id, failure)
	return err
}

func (j mcpRun) check(ctx context.Context, tx pgx.Tx) error {
	if j.actor == "" {
		return errConfig
	}
	if j.evidence != nil {
		e := j.evidence
		if err := e.job.authorize(ctx, tx); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT true FROM mcp_bindings b JOIN workspace_repositories r ON r.workspace_id=b.workspace_id
 JOIN investigations i ON i.workspace_id=r.workspace_id AND i.settings=r.investigation_settings
 WHERE b.workspace_id=$1 AND b.source_id=$2 AND b.manager_id=$3 AND r.github_repository_id=$4 AND i.id=$5 AND i.status='running'
 AND b.tool=$6 AND b.evidence_service=$7 AND b.evidence_environment=$8`, j.ws, j.source, j.actor, e.job.repo, e.job.id, e.tool, e.service, e.environment).Scan(&ok); err != nil {
			return err
		}
	} else if _, err := lockAndAuthorize(ctx, tx, j.ws, j.actor, permManageRepositories); err != nil {
		return err
	}
	var allowed bool
	return tx.QueryRow(ctx, `SELECT true FROM mcp_runs j JOIN signal_sources s ON s.id=j.source_id AND s.workspace_id=j.workspace_id
 JOIN workspace_repositories r ON r.workspace_id=j.workspace_id AND r.github_repository_id=s.repository_id
 WHERE j.id=$1 AND j.workspace_id=$2 AND s.kind='mcp' AND r.status='active' AND j.status='running'
 FOR SHARE OF r,s FOR UPDATE OF j`, j.id, j.ws).Scan(&allowed)
}

func (h *Handler) executeMCP(ctx context.Context, j mcpRun) string {
	db := h.service.store.db
	var name, tool string
	var encrypted, hash []byte
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.check(ctx, tx); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT profile,profile_hash,settings,tool FROM mcp_bindings WHERE workspace_id=$1 AND source_id=$2`, j.ws, j.source).Scan(&name, &hash, &encrypted, &tool)
	}); err != nil {
		return "access_revoked"
	}
	cipher, err := h.sourceCipher()
	if err != nil {
		return "credentials"
	}
	raw, err := cipher.Open(nil, nil, encrypted, sourceContext(j.ws, j.source, "managed-mcp"))
	var settings mcpSettings
	if err != nil || json.Unmarshal(raw, &settings) != nil {
		return "credentials"
	}
	if !mcpEnabled() {
		return "mcp_disabled"
	}
	policy, err := readPolicy(ctx, db)
	if err != nil || policy.permits(settings.Connection) != nil {
		return "policy_denied"
	}
	p, ok := settings.resolve(name)
	discover := j.action == "discover"
	if !ok || !bytes.Equal(hash, p.hash()) || (!discover && (tool == "" || (settings.Connection == nil && !slices.Contains(p.Tools, tool)))) {
		return "profile_changed"
	}
	if j.evidence != nil && settings.Connection == nil {
		return "policy_denied"
	}
	program := buildMCPProgram(p, settings, tool, discover, j.evidence != nil)
	out, err := h.execution.Execute(ctx, program, p.Domains...)
	if err != nil {
		if errors.Is(err, errDestination) {
			return "unsafe_or_unresolved_host"
		}
		if errors.Is(err, errPolicy) {
			return "network_policy_failed"
		}
		return "sprite_failed"
	}
	_, tail, ok := bytes.Cut(out, []byte("MCP_RESULT:"))
	value, _, end := bytes.Cut(tail, []byte(":END"))
	if !ok || !end {
		return "tool_failed"
	}
	data, err := base64.StdEncoding.DecodeString(string(value))
	if err != nil || len(data) > 512<<10 || !bytes.HasPrefix(data, []byte("[")) {
		return "invalid_result"
	}
	catalog := []string{}
	events := []signals.Event{}
	if discover {
		var names []string
		if json.Unmarshal(data, &names) != nil {
			return "invalid_result"
		}
		for _, n := range names {
			if len(catalog) < 200 && validTool.MatchString(n) && (settings.Connection != nil || slices.Contains(p.Tools, n)) && !slices.Contains(catalog, n) {
				catalog = append(catalog, n)
			}
		}
		if len(catalog) == 0 {
			return "no_allowed_tools"
		}
	} else {
		var rows []json.RawMessage
		if json.Unmarshal(data, &rows) != nil || len(rows) > 100 {
			return "invalid_result"
		}
		a, _ := signals.Lookup("mcp")
		for _, row := range rows {
			batch, err := a.Prepare("", row)
			if err != nil {
				return "invalid_result"
			}
			events = append(events, batch...)
		}
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.check(ctx, tx); err != nil {
			return err
		}
		if discover {
			names, _ := json.Marshal(catalog)
			if _, err := tx.Exec(ctx, `UPDATE mcp_bindings SET tools=$3 WHERE workspace_id=$1 AND source_id=$2`, j.ws, j.source, names); err != nil {
				return err
			}
		}
		if j.evidence != nil {
			policy, err := readPolicy(ctx, tx)
			if err != nil || policy.permits(settings.Connection) != nil {
				return errConfig
			}
			for _, event := range events {
				if settings.Token != "" && strings.Contains(event.Title, settings.Token) {
					return errConfig
				}
			}
			j.evidence.filter(events)
		} else {
			for _, e := range events {
				if err := recordSignal(ctx, tx, j.ws, j.source, e); err != nil {
					return err
				}
			}
		}
		count := len(events) + len(catalog)
		if j.evidence != nil {
			count = len(j.evidence.matches)
		}
		if _, err := tx.Exec(ctx, `UPDATE mcp_runs SET status='completed',records=$3,finished_at=now() WHERE workspace_id=$1 AND id=$2`, j.ws, j.id, count); err != nil {
			return err
		}
		return auditEvent(ctx, tx, j.ws, j.actor, "mcp_completed", map[string]any{"source_id": j.source, "run_id": j.id, "records": count})
	})
	if err != nil {
		return "save_failed"
	}
	return ""
}

// Only the connector-specific token travels to the Sprite. The API receives
// normalized records on stdout, so no callback URL or ingestion key is needed.
func mcpProgram(p mcpProfile, s mcpSettings, tool string, discover bool) []byte {
	return buildMCPProgram(p, s, tool, discover, false)
}
func buildMCPProgram(p mcpProfile, s mcpSettings, tool string, discover, readOnly bool) []byte {
	config := map[string]any{"require_read_only": readOnly, "tool": tool, "arguments": s.Arguments, "items": s.Items, "fields": s.Fields}
	if p.URL != "" {
		config["url"] = p.URL
	} else {
		config["command"] = p.Command
		config["args"] = append([]string{}, p.Args...)
		config["pass_env"] = []string{"MCP_TOKEN"}
	}
	payload, _ := json.Marshal(map[string]any{"config": config, "token": s.Token, "discover": discover})
	// Load the shared CLI as a module, bypassing its local delivery entrypoint.
	code := "__name__ = 'managed'\n" + tools.Bridge + `
import base64
job = json.loads(base64.b64decode('` + base64.StdEncoding.EncodeToString(payload) + `'))
os.environ['MCP_TOKEN'] = job['token']
# A network policy makes the host re-sign HTTPS with a per-environment CA and
# points these variables at it. They hold file paths, not secrets. Without them
# a stdio server cannot install its pinned package.
if 'pass_env' in job['config']:
    job['config']['pass_env'] += [k for k in ` + trustVariables + ` if k in os.environ]
result = asyncio.run(asyncio.wait_for(collect(job['config'], discover=job['discover']), 120))
print('MCP_RESULT:' + base64.b64encode(json.dumps(result).encode()).decode() + ':END')
`
	return []byte(`import subprocess, base64
subprocess.run(['uv','run','--no-project','--with','mcp==1.30.0','python','-'], input=base64.b64decode('` + base64.StdEncoding.EncodeToString([]byte(code)) + `'), check=True, timeout=220)
`)
}
