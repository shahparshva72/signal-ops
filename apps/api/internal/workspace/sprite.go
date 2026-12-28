package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

//go:embed analyze.py
var agentScript string

var errAnalysis = errors.New("invalid sprite response")

func analyzeSnapshot(ctx context.Context, archive []byte) (json.RawMessage, error) {
	model, err := AnalysisModel()
	if err != nil {
		return nil, err
	}
	// Only base64 literals are interpolated into the program. Secrets never enter URLs.
	var script bytes.Buffer
	script.WriteString(agentScript + "\nanalyze(base64.b64decode('")
	enc := base64.NewEncoder(base64.StdEncoding, &script)
	_, _ = enc.Write(archive)
	_ = enc.Close()
	script.WriteString("'), base64.b64decode('")
	script.WriteString(base64.StdEncoding.EncodeToString([]byte(os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"))))
	script.WriteString("').decode(), base64.b64decode('")
	script.WriteString(base64.StdEncoding.EncodeToString([]byte(model)))
	script.WriteString("').decode())\n")
	out, err := (spriteProvider{}).Execute(ctx, script.Bytes())
	if err != nil {
		return nil, err
	}
	return decodeMemory(out)
}

var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]{0,99}$`)

// AnalysisModel is any alias or full model name the Claude Code CLI accepts for
// the subscription behind CLAUDE_CODE_OAUTH_TOKEN, e.g. haiku, sonnet, opus.
func AnalysisModel() (string, error) {
	model := os.Getenv("CLAUDE_CODE_MODEL")
	if model == "" {
		return "haiku", nil
	}
	if !modelPattern.MatchString(model) {
		return "", errors.New("CLAUDE_CODE_MODEL is not a valid model name")
	}
	return model, nil
}

func randBytes() []byte {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return b
}

func decodeMemory(out []byte) (json.RawMessage, error) {
	_, tail, ok := bytes.Cut(out, []byte("SIGNALOPS_RESULT:"))
	value, _, end := bytes.Cut(tail, []byte(":END"))
	if !ok || !end {
		return nil, errAnalysis
	}
	raw, err := base64.StdEncoding.DecodeString(string(value))
	var memory map[string]string
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &memory) != nil || len(memory) != 9 {
		return nil, errAnalysis
	}
	for _, key := range []string{"product", "architecture", "directories", "workflows", "endpoints", "database", "dependencies", "authentication", "references"} {
		if strings.TrimSpace(memory[key]) == "" {
			return nil, errAnalysis
		}
	}
	return raw, nil
}

// ExecutionProvider owns a single disposable execution environment per invocation.
type ExecutionProvider interface {
	Execute(context.Context, []byte, ...string) ([]byte, error)
}

type spriteProvider struct {
	namePrefix string
	transport  http.RoundTripper
	lookup     lookupIP
}

func (p spriteProvider) Execute(ctx context.Context, program []byte, domains ...string) ([]byte, error) {
	if len(domains) > 0 {
		if err := p.checkHosts(ctx, domains); err != nil {
			return nil, err
		}
	}
	prefix := p.namePrefix
	if prefix == "" {
		prefix = "signalops-"
	}
	name := prefix + hex.EncodeToString(randBytes())
	client := http.Client{Transport: p.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(ctx context.Context, method, path, mime string, body io.Reader) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, "https://api.sprites.dev/v1/sprites"+path, body)
		if err != nil {
			return nil, errAnalysis
		}
		req.Header.Set("Authorization", "Bearer "+os.Getenv("SPRITES_TOKEN"))
		req.Header.Set("Content-Type", mime)
		if policyPath(path) {
			req.Header.Set("Sprites-Api-Version", "2026-12-01")
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, errAnalysis
		}
		defer res.Body.Close()
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return nil, errAnalysis
		}
		return io.ReadAll(io.LimitReader(res.Body, 1<<20))
	}
	payload, _ := json.Marshal(map[string]string{"name": name})
	if _, err := call(ctx, "POST", "", "application/json", bytes.NewReader(payload)); err != nil {
		return nil, err
	}
	destroy := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := call(cleanup, "DELETE", "/"+name, "application/json", nil); err != nil {
			slog.Warn("sprite cleanup required", "sprite", name)
		}
	}
	if p.namePrefix == "" {
		defer destroy()
	} else {
		// Only dedicated connector Sprites have custom prefixes. Wait for normal
		// deletion, but let a slow DELETE finish on its independent cleanup deadline.
		defer func() {
			done := make(chan struct{})
			go func() { defer close(done); destroy() }()
			select {
			case <-done:
			case <-ctx.Done():
			}
		}()
	}

	if len(domains) > 0 {
		policy := networkFor(domains)
		body, _ := json.Marshal(policy)
		path := "/" + name + "/policy/network"
		if _, err := call(ctx, "POST", path, "application/json", bytes.NewReader(body)); err != nil {
			return nil, errPolicy
		}
		readback, err := call(ctx, "GET", path, "application/json", nil)
		if err != nil || !policy.matches(readback) {
			return nil, errPolicy
		}
		if err := p.checkHosts(ctx, domains); err != nil {
			return nil, err
		}
	}
	return call(ctx, "POST", "/"+name+"/exec?cmd=python3&stdin=true", "application/octet-stream", bytes.NewReader(program))
}
