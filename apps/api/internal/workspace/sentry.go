package workspace

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

var organizationSlug = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")

// Discovery is optional. The read token is used once, only against Sentry
// Cloud, and is distinct from the integration's webhook signing secret.
func (h *Handler) sentryProjects(w http.ResponseWriter, r *http.Request) {
	if err := require(currentMembership(r), permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var input struct {
		Organization string `json:"organization"`
		Token        string `json:"token"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	if !organizationSlug.MatchString(input.Organization) || len(input.Token) > 2048 || strings.TrimSpace(input.Token) == "" || strings.ContainsAny(input.Token, "\r\n") {
		respond.Error(w, 400, "invalid_request")
		return
	}
	endpoint := "https://sentry.io/api/0/organizations/" + input.Organization + "/projects/"
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		respond.Error(w, 400, "invalid_request")
		return
	}
	req.Header.Set("Authorization", "Bearer "+input.Token)
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		respond.Error(w, 502, "sentry_unavailable")
		return
	}
	defer res.Body.Close()
	projects := []struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
	}{}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&projects) != nil || projects == nil {
		respond.Error(w, 502, "sentry_unavailable")
		return
	}
	respond.JSON(w, 200, projects)
}
