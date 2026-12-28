package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

//go:embed pinecone.py
var pineconeScript string

var pineconeGateway = regexp.MustCompile(`^(http://sprite\.internal|https://api\.sprites\.dev)/v1/gateway/pinecone/[A-Za-z0-9_-]{1,128}$`)

func (j analysisJob) pineconePrefix() string {
	sum := sha256.Sum256(j.memoryAAD())
	return fmt.Sprintf("so-pc-%x-", sum[:12])
}

func (h *Handler) spriteRank(ctx context.Context, j analysisJob, gateway, title string, items []pastIncident) ([]pastIncident, bool) {
	if !pineconeGateway.MatchString(gateway) || len(items) == 0 {
		return nil, false
	}
	payload, _ := json.Marshal(map[string]any{"gateway": gateway, "body": json.RawMessage(rankRequest(title, items))})
	program := pineconeScript + "\nrank('" + base64.StdEncoding.EncodeToString(payload) + "')\n"
	runner := h.execution
	if sp, ok := runner.(spriteProvider); ok {
		sp.namePrefix = j.pineconePrefix()
		runner = sp
	}
	budget := 15 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/4)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	out, err := runner.Execute(ctx, []byte(program))
	_, tail, ok := bytes.Cut(out, []byte("RANK:"))
	value, _, end := bytes.Cut(tail, []byte(":END"))
	if err != nil || !ok || !end || len(value) > 44000 {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(string(value))
	if err != nil {
		return nil, false
	}
	return rankResponse(raw, items)
}
