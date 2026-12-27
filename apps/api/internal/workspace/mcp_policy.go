package workspace

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

var errMCPDisabled = &Error{503, "mcp_disabled"}
var errMCPBudget = &Error{429, "mcp_daily_limit"}
var errMCPSources = &Error{409, "mcp_source_limit"}
var errMCPHost = &Error{403, "mcp_host_denied"}
var errMCPPackage = &Error{403, "mcp_package_denied"}

func mcpEnabled() bool { return strings.TrimSpace(os.Getenv("SPRITES_TOKEN")) != "" }

type mcpPolicy struct {
	Hosts    []string `json:"hosts"`
	Packages []string `json:"packages"`
	Sources  int      `json:"sources"`
	Daily    int      `json:"daily"`
	Global   int      `json:"global_daily"`
}

func (p mcpPolicy) valid() bool {
	if p.Hosts == nil || p.Packages == nil || len(p.Hosts) > 100 || len(p.Packages) > 100 || p.Sources < 1 || p.Sources > 100 || p.Daily < 1 || p.Daily > 10000 || p.Global < 1 || p.Global > 100000 {
		return false
	}
	for _, host := range p.Hosts {
		if !allowedHost(host) {
			return false
		}
	}
	for _, pkg := range p.Packages {
		if len(pkg) > 200 || (!npmSpec.MatchString(pkg) && !pythonSpec.MatchString(pkg)) {
			return false
		}
	}
	return true
}

func (p mcpPolicy) permits(c *mcpConnection) error {
	if c == nil {
		return nil
	} // pre-existing operator-defined profile
	_, ok := c.resolve()
	if !ok {
		return errConfig
	}
	if c.Transport == "https" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || !slices.Contains(p.Hosts, strings.ToLower(u.Hostname())) {
			return errMCPHost
		}
	} else {
		if !slices.Contains(p.Packages, c.Package) {
			return errMCPPackage
		}
		for _, host := range c.Hosts {
			if !slices.Contains(p.Hosts, host) {
				return errMCPHost
			}
		}
	}
	return nil
}

type policyReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readPolicy(ctx context.Context, db policyReader) (mcpPolicy, error) {
	var p mcpPolicy
	err := db.QueryRow(ctx, "SELECT hosts,packages,sources,daily,global_daily FROM mcp_policy WHERE singleton").Scan(&p.Hosts, &p.Packages, &p.Sources, &p.Daily, &p.Global)
	return p, err
}

func (h *Handler) executionPolicy(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	user, ok := auth.CurrentUser(r.Context())
	operator := ok && user.GitHubID > 0 && strconv.FormatInt(user.GitHubID, 10) == os.Getenv("MCP_OPERATOR_GITHUB_ID")
	ctx := r.Context()
	db := h.service.store.db
	if r.Method == http.MethodGet {
		p, err := readPolicy(ctx, db)
		if err != nil {
			h.writeError(w, err)
			return
		}
		if !operator {
			p.Hosts = []string{}
			p.Packages = []string{}
		}
		respond.JSON(w, 200, map[string]any{"operator": operator, "enabled": mcpEnabled(), "policy": p})
		return
	}
	if !operator {
		h.writeError(w, ErrInsufficientRole)
		return
	}
	var p mcpPolicy
	if !decodeBody(w, r, &p) {
		return
	}
	if !p.valid() {
		respond.Error(w, 400, "invalid_mcp_policy")
		return
	}
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := lockAndAuthorize(ctx, tx, m.WorkspaceID, m.UserID, permManageRepositories); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE mcp_policy SET hosts=$1,packages=$2,sources=$3,daily=$4,global_daily=$5 WHERE singleton", p.Hosts, p.Packages, p.Sources, p.Daily, p.Global); err != nil {
			return err
		}
		return auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "mcp_policy_updated", map[string]any{"sources": p.Sources, "daily": p.Daily, "global_daily": p.Global})
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, p)
}
