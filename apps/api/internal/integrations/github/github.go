package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/oauth2"
)

var ErrReauthorize = errors.New("github reauthorization required")
var ErrForbidden = errors.New("access denied")
var ErrNotFound = fmt.Errorf("not found: %w", ErrForbidden)
var ErrUnavailable = errors.New("github unavailable")

type Client struct {
	OAuth   oauth2.Config
	HTTP    *http.Client
	APIBase string
}

type User struct {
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
	DefaultBranch  string `json:"default_branch"`
	Selected       bool   `json:"selected"`
}

type Event struct {
	Name                 string      `json:"-"`
	Action               string      `json:"action"`
	SenderID             int64       `json:"-"`
	InstallationID       int64       `json:"-"`
	RemovedRepositoryIDs []int64     `json:"-"`
	Repository           *Repository `json:"repository"`
}

func (e *Event) UnmarshalJSON(data []byte) error {
	var payload struct {
		Action string `json:"action"`
		Sender struct {
			ID int64 `json:"id"`
		} `json:"sender"`
		Installation struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Removed []struct {
			ID int64 `json:"id"`
		} `json:"repositories_removed"`
		Repository *Repository `json:"repository"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}
	e.Action = payload.Action
	e.SenderID = payload.Sender.ID
	e.InstallationID = payload.Installation.ID
	e.Repository = payload.Repository
	e.RemovedRepositoryIDs = e.RemovedRepositoryIDs[:0]
	for _, repository := range payload.Removed {
		e.RemovedRepositoryIDs = append(e.RemovedRepositoryIDs, repository.ID)
	}
	return nil
}

func New(clientID, clientSecret, redirectURL string) *Client {
	return &Client{
		OAuth:   oauth2.Config{ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL, Scopes: []string{"offline_access"}, Endpoint: oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}},
		HTTP:    &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		APIBase: "https://api.github.com",
	}
}

func (c *Client) OAuthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, c.HTTP)
}

func (c *Client) get(ctx context.Context, token, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.APIBase+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "SignalOps")
	response, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("github request failed: %w", ErrUnavailable)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized:
		return ErrReauthorize
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("github returned status %d: %w", response.StatusCode, ErrUnavailable)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(result); err != nil {
		return fmt.Errorf("invalid github response: %w", ErrUnavailable)
	}
	return nil
}

func (c *Client) User(ctx context.Context, token string) (User, error) {
	var user User
	err := c.get(ctx, token, "/user", &user)
	if err == nil && (user.ID <= 0 || user.Login == "") {
		err = fmt.Errorf("invalid github identity: %w", ErrUnavailable)
	}
	return user, err
}

func (c *Client) UserByLogin(ctx context.Context, token, login string) (User, error) {
	var user User
	err := c.get(ctx, token, "/users/"+url.PathEscape(login), &user)
	if err == nil && (user.ID <= 0 || user.Login == "") {
		err = fmt.Errorf("invalid github identity: %w", ErrUnavailable)
	}
	return user, err
}

func (c *Client) Installations(ctx context.Context, token string) ([]Installation, error) {
	all := make([]Installation, 0)
	for page := 1; page <= 20; page++ {
		var body struct {
			Installations []Installation `json:"installations"`
		}
		if err := c.get(ctx, token, "/user/installations?per_page=100&page="+strconv.Itoa(page), &body); err != nil {
			return nil, err
		}
		all = append(all, body.Installations...)
		if len(body.Installations) < 100 {
			return all, nil
		}
	}
	return nil, fmt.Errorf("too many installations; narrow application access: %w", ErrUnavailable)
}

func (c *Client) Repositories(ctx context.Context, token string, installationID int64) ([]Repository, error) {
	all := make([]Repository, 0)
	for page := 1; page <= 20; page++ {
		var body struct {
			Repositories []Repository `json:"repositories"`
		}
		path := fmt.Sprintf("/user/installations/%d/repositories?per_page=100&page=%d", installationID, page)
		if err := c.get(ctx, token, path, &body); err != nil {
			return nil, err
		}
		for _, repo := range body.Repositories {
			if repo.ID <= 0 || repo.FullName == "" {
				return nil, fmt.Errorf("invalid github repository: %w", ErrUnavailable)
			}
			repo.InstallationID = installationID
			all = append(all, repo)
		}
		if len(body.Repositories) < 100 {
			return all, nil
		}
	}
	return nil, fmt.Errorf("too many repositories; narrow installation access: %w", ErrUnavailable)
}
