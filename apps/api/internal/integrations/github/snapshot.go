package github

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
)

var commitID = regexp.MustCompile("^[a-f0-9]{40}$")

func (c *Client) Revision(ctx context.Context, token string, installation, id int64) (string, error) {
	repos, err := c.Repositories(ctx, token, installation)
	if err != nil {
		return "", err
	}
	for _, repo := range repos {
		if repo.ID != id {
			continue
		}
		var head struct{ SHA string }
		if err := c.get(ctx, token, fmt.Sprintf("/repositories/%d/commits/HEAD", id), &head); err != nil {
			return "", err
		}
		if !commitID.MatchString(head.SHA) {
			return "", ErrUnavailable
		}
		return head.SHA, nil
	}
	return "", ErrForbidden
}

func (c *Client) Snapshot(ctx context.Context, token string, id int64, sha string) ([]byte, error) {
	if !commitID.MatchString(sha) {
		return nil, ErrUnavailable
	}
	path := fmt.Sprintf("%s/repositories/%d/tarball/%s", c.APIBase, id, sha)
	req, err := http.NewRequestWithContext(ctx, "GET", path, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := *c.HTTP
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) != 1 || next.URL.Scheme != "https" || next.URL.Host != "codeload.github.com" || next.URL.User != nil {
			return http.ErrUseLastResponse
		}
		next.Header.Del("Authorization")
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	const limit = 24 << 20
	if res.StatusCode != 200 || res.ContentLength > limit {
		return nil, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil, ErrUnavailable
	}
	return data, nil
}
