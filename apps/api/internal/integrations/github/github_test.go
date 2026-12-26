package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRepositoryAccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Error("missing user authorization")
		}
		if r.URL.Path != "/user/installations/42/repositories" {
			t.Error("wrong endpoint")
		}
		if r.URL.Query().Get("page") == "1" {
			repos := make([]Repository, 100)
			for i := range repos {
				repos[i] = Repository{ID: int64(i + 1), FullName: "owner/repository"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": repos})
		} else {
			_, _ = w.Write([]byte(`{"repositories":[{"id":101,"full_name":"owner/final","private":true,"default_branch":"main"}]}`))
		}
	}))
	defer server.Close()
	client := New("id", "secret", "http://localhost/callback")
	client.APIBase = server.URL
	client.HTTP = server.Client()
	repos, err := client.Repositories(context.Background(), "user-token", 42)
	if err != nil || len(repos) != 101 || repos[100].InstallationID != 42 || !repos[100].Private || repos[100].DefaultBranch != "main" {
		t.Fatalf("pagination/access mapping failed: %v", err)
	}
}

func TestErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/missing" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(403)
	}))
	defer server.Close()
	client := New("id", "secret", "http://localhost/callback")
	client.APIBase = server.URL
	client.HTTP = server.Client()
	_, err := client.UserByLogin(context.Background(), "token", "missing")
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("not found error does not preserve forbidden matching: %v", err)
	}
	_, err = client.UserByLogin(context.Background(), "token", "forbidden")
	if !errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
		t.Fatalf("forbidden mapping failed: %v", err)
	}
}
func TestMalformedResponsesAreUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user", "/users/broken":
			_, _ = w.Write([]byte(`{"id":0,"login":""}`))
		default:
			_, _ = w.Write([]byte(`{"repositories":[{"id":0,"full_name":""}]}`))
		}
	}))
	defer server.Close()
	client := New("id", "secret", "http://localhost/callback")
	client.APIBase = server.URL
	client.HTTP = server.Client()
	if _, err := client.User(context.Background(), "token"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid user error: %v", err)
	}
	if _, err := client.UserByLogin(context.Background(), "token", "broken"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid user by login error: %v", err)
	}
	if _, err := client.Repositories(context.Background(), "token", 42); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid repository error: %v", err)
	}
}
