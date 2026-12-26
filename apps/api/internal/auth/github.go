package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/oauth2"
)

var ErrReauthorize = errors.New("github reauthorization required")
var ErrForbidden = errors.New("access denied")

type GitHub struct {
	OAuth   oauth2.Config
	HTTP    *http.Client
	APIBase string
}

type GitHubUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
}

type Installation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
	} `json:"account"`
}

type Repository struct {
	ID             int64  `json:"id"`
	InstallationID int64  `json:"installation_id"`
	FullName       string `json:"full_name"`
	Private        bool   `json:"private"`
	Selected       bool   `json:"selected"`
}

func NewGitHub(c Config) *GitHub {
	return &GitHub{
		OAuth:   oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.BaseURL + "/api/auth/github/callback", Scopes: []string{"offline_access"}, Endpoint: oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}},
		HTTP:    &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		APIBase: "https://api.github.com",
	}
}

func (g *GitHub) oauthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, g.HTTP)
}

func (g *GitHub) get(ctx context.Context, token, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.APIBase+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "SignalOps")
	response, err := g.HTTP.Do(req)
	if err != nil {
		return errors.New("github request failed")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return ErrReauthorize
	}
	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusNotFound {
		return ErrForbidden
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("github returned status %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(result); err != nil {
		return errors.New("invalid github response")
	}
	return nil
}

func (g *GitHub) user(ctx context.Context, token string) (GitHubUser, error) {
	var user GitHubUser
	err := g.get(ctx, token, "/user", &user)
	if err == nil && (user.ID <= 0 || user.Login == "") {
		err = errors.New("invalid github identity")
	}
	return user, err
}

func (g *GitHub) installations(ctx context.Context, token string) ([]Installation, error) {
	all := make([]Installation, 0)
	for page := 1; page <= 20; page++ {
		var body struct {
			Installations []Installation `json:"installations"`
		}
		if err := g.get(ctx, token, "/user/installations?per_page=100&page="+strconv.Itoa(page), &body); err != nil {
			return nil, err
		}
		all = append(all, body.Installations...)
		if len(body.Installations) < 100 {
			return all, nil
		}
	}
	return nil, errors.New("too many installations; narrow application access")
}

func (g *GitHub) repositories(ctx context.Context, token string, installationID int64) ([]Repository, error) {
	all := make([]Repository, 0)
	for page := 1; page <= 20; page++ {
		var body struct {
			Repositories []Repository `json:"repositories"`
		}
		path := fmt.Sprintf("/user/installations/%d/repositories?per_page=100&page=%d", installationID, page)
		if err := g.get(ctx, token, path, &body); err != nil {
			return nil, err
		}
		for _, repo := range body.Repositories {
			if repo.ID <= 0 || repo.FullName == "" {
				return nil, errors.New("invalid github repository")
			}
			repo.InstallationID = installationID
			all = append(all, repo)
		}
		if len(body.Repositories) < 100 {
			return all, nil
		}
	}
	return nil, errors.New("too many repositories; narrow installation access")
}
