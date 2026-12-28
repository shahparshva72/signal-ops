package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

type memoryPreference struct {
	Gateway string `json:"gateway,omitempty"`
	Mode    string `json:"mode"`
	Key     string `json:"key,omitempty"`
}

func (j analysisJob) memoryAAD() []byte {
	return []byte("incident-memory:" + j.user + ":" + string(j.investigationKey()))
}

func (h *Handler) saveMemory(ctx context.Context, tx pgx.Tx, j analysisJob, p memoryPreference) error {
	invalid := &Error{400, "invalid_memory_settings"}
	if p.Mode != "sprites" && p.Gateway != "" || p.Mode != "pinecone" && p.Key != "" {
		return invalid
	}
	if p.Mode == "off" {
		_, err := tx.Exec(ctx, `DELETE FROM incident_memory_preferences WHERE workspace_id=$1 AND repository_id=$2 AND user_id=$3`, j.workspace, j.repo, j.user)
		return err
	}
	var encrypted []byte
	switch p.Mode {
	case "local":
	case "sprites":
		if !pineconeGateway.MatchString(p.Gateway) {
			return invalid
		}
		cipher, err := h.sourceCipher()
		if err != nil {
			return err
		}
		encrypted = cipher.Seal(nil, nil, []byte(p.Gateway), append(j.memoryAAD(), ":sprites"...))
	case "pinecone":
		if p.Key == "" {
			// A blank input keeps this user's key only on the same installation.
			tag, err := tx.Exec(ctx, `UPDATE incident_memory_preferences SET mode='pinecone' WHERE workspace_id=$1 AND repository_id=$2 AND user_id=$3 AND installation_id=$4 AND mode='pinecone' AND credential IS NOT NULL`, j.workspace, j.repo, j.user, j.installation)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return invalid
			}
			return nil
		}
		if !validPineconeKey(p.Key) {
			return invalid
		}
		cipher, err := h.sourceCipher()
		if err != nil {
			return err
		}
		encrypted = cipher.Seal(nil, nil, []byte(p.Key), j.memoryAAD())
	default:
		return invalid
	}
	_, err := tx.Exec(ctx, `INSERT INTO incident_memory_preferences(workspace_id,repository_id,user_id,installation_id,mode,credential)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(workspace_id,repository_id,user_id) DO UPDATE SET installation_id=excluded.installation_id,mode=excluded.mode,credential=excluded.credential`, j.workspace, j.repo, j.user, j.installation, p.Mode, encrypted)
	return err
}

type pastIncident struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Commit     string `json:"commit"`
	Hypothesis string `json:"hypothesis,omitempty"`
	Fix        string `json:"fix,omitempty"`
}

// Use the original private reports as the durable store. A deleted report
// disappears from retrieval without a second copy or an external index.
func (j investigationJob) recall(ctx context.Context, tx pgx.Tx) (string, []byte, []pastIncident, error) {
	var mode string
	var key []byte
	err := tx.QueryRow(ctx, `SELECT coalesce((SELECT mode FROM incident_memory_preferences WHERE workspace_id=$1 AND repository_id=$2 AND user_id=$3 AND installation_id=$4),'off'),
 (SELECT credential FROM incident_memory_preferences WHERE workspace_id=$1 AND repository_id=$2 AND user_id=$3 AND installation_id=$4)`, j.workspace, j.repo, j.user, j.installation).Scan(&mode, &key)
	if err != nil || mode == "off" {
		return mode, nil, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id::text,title,commit_sha,hypothesis,fix FROM (
 SELECT DISTINCT ON (coalesce(s.incident_id,s.id)) i.id,s.title,i.commit_sha,i.created_at,
 i.report->>'hypothesis' hypothesis,i.report->>'fix' fix
 FROM investigations i JOIN repository_analyses a ON a.workspace_id=i.workspace_id AND a.id=i.analysis_id
 JOIN signals s ON s.workspace_id=i.workspace_id AND s.id=i.signal_id
 JOIN signals current_signal ON current_signal.workspace_id=i.workspace_id AND current_signal.id=$5
 WHERE i.workspace_id=$1 AND a.github_repository_id=$2 AND i.requested_by=$3 AND a.installation_id=$4
 AND i.status='completed' AND i.signal_id<>$5 AND coalesce(s.incident_id,s.id)<>coalesce(current_signal.incident_id,current_signal.id)
 ORDER BY coalesce(s.incident_id,s.id),i.created_at DESC,i.id
 ) recent ORDER BY created_at DESC,id LIMIT 20`, j.workspace, j.repo, j.user, j.installation, j.signal)
	if err != nil {
		return "", nil, nil, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pastIncident, error) {
		var r pastIncident
		err := row.Scan(&r.ID, &r.Title, &r.Commit, &r.Hypothesis, &r.Fix)
		r.Title = prefix(r.Title, 240)
		r.Hypothesis = prefix(r.Hypothesis, 350)
		r.Fix = prefix(r.Fix, 250)
		return r, err
	})
	return mode, key, items, err
}

func localRecall(title string, items []pastIncident) []pastIncident {
	words := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	terms := map[string]bool{}
	for _, w := range words(title) {
		if len(w) > 2 {
			terms[w] = true
		}
	}
	scores := map[string]int{}
	var matches []pastIncident
	for _, r := range items {
		seen := map[string]bool{}
		for _, w := range words(r.Title) {
			if terms[w] && !seen[w] {
				scores[r.ID]++
				seen[w] = true
			}
		}
		if scores[r.ID] > 0 {
			matches = append(matches, r)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return scores[matches[i].ID] > scores[matches[j].ID] })
	return matches[:min(len(matches), 3)]
}

func rankRequest(title string, items []pastIncident) []byte {
	docs := make([]map[string]string, len(items))
	for i, r := range items {
		docs[i] = map[string]string{"text": r.Title}
	}
	n := min(3, len(items))
	body, _ := json.Marshal(map[string]any{"model": "bge-reranker-v2-m3", "query": prefix(title, 240), "documents": docs, "top_n": n, "return_documents": false})
	return body
}

func validPineconeKey(key string) bool {
	return key != "" && len(key) <= 512 && !strings.Contains(key, "://") &&
		strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func rerank(ctx context.Context, transport http.RoundTripper, key, title string, items []pastIncident) ([]pastIncident, bool) {
	// Older preferences may contain a gateway URL pasted into the key field.
	if !validPineconeKey(key) {
		return nil, false
	}
	body := rankRequest(title, items)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.pinecone.io/rerank", bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Api-Key", key)
	req.Header.Set("X-Pinecone-Api-Version", "2026-04")
	client := http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 32769))
	if err != nil {
		return nil, false
	}
	return rankResponse(raw, items)
}

func rankResponse(raw []byte, items []pastIncident) ([]pastIncident, bool) {
	n := min(3, len(items))
	var result struct {
		Data []struct {
			Index *int `json:"index"`
		} `json:"data"`
	}
	if len(raw) > 32768 || json.Unmarshal(raw, &result) != nil || len(result.Data) != n {
		return nil, false
	}
	seen := map[int]bool{}
	var ranked []pastIncident
	for _, d := range result.Data {
		if d.Index == nil || *d.Index < 0 || *d.Index >= len(items) || seen[*d.Index] {
			return nil, false
		}
		seen[*d.Index] = true
		ranked = append(ranked, items[*d.Index])
	}
	return ranked, true
}
