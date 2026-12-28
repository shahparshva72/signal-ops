package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

//go:embed exa.py
var exaScript string

var exaGateway = regexp.MustCompile(`^(http://sprite\.internal|https://api\.sprites\.dev)/v1/gateway/exa/[A-Za-z0-9_-]{1,128}$`)

func (p investigationSettings) validExa() bool {
	return p.ExaGateway == "" && p.ExaQuery == "" || exaGateway.MatchString(p.ExaGateway) && len(p.ExaQuery) <= 240 && strings.TrimSpace(p.ExaQuery) != "" && !strings.ContainsAny(p.ExaQuery, "\x00\r\n")
}

func (j analysisJob) exaPrefix() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", j.workspace, j.repo)))
	return fmt.Sprintf("so-exa-%x-", sum[:12])
}

type exaResult struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Text  string `json:"text,omitempty"`
}

func exaResults(out []byte) []exaResult {
	_, tail, ok := bytes.Cut(out, []byte("EXA:"))
	value, _, end := bytes.Cut(tail, []byte(":END"))
	if !ok || !end || len(value) > 65536 {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(string(value))
	var rows []exaResult
	if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) > 3 {
		return nil
	}
	results := []exaResult{}
	for _, r := range rows {
		u, err := url.Parse(r.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(r.URL) > 512 || strings.ContainsAny(r.URL, "\\\x00") || strings.ContainsRune(r.Title+r.Text, 0) {
			continue
		}
		r.Title = prefix(r.Title, 140)
		r.Text = prefix(r.Text, 500)
		results = append(results, r)
	}
	return results
}

func (h *Handler) searchExa(ctx context.Context, j analysisJob, p investigationSettings) []exaResult {
	if !p.validExa() || p.ExaGateway == "" {
		return nil
	}
	data, _ := json.Marshal(map[string]string{"gateway": p.ExaGateway, "query": p.ExaQuery})
	program := exaScript + "\nsearch('" + base64.StdEncoding.EncodeToString(data) + "')\n"
	runner := h.execution
	if sp, ok := runner.(spriteProvider); ok {
		sp.namePrefix = j.exaPrefix()
		runner = sp
	}
	// Leave most of a short investigation timeout for the diagnosis.
	ctx, cancel := context.WithTimeout(ctx, min(20, time.Duration(p.Timeout)/3)*time.Second)
	defer cancel()
	out, err := runner.Execute(ctx, []byte(program))
	if err != nil {
		return nil
	}
	return exaResults(out)
}
