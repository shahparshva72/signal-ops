package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

func (h *Handler) publishSentryReport(parent context.Context, j investigationJob, team string, report []byte) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	var d diagnosis
	if json.Unmarshal(report, &d) != nil {
		return
	}
	cipher, err := h.sourceCipher()
	if err != nil {
		return
	}
	data, err := cipher.Open(nil, nil, j.settings, j.investigationKey())
	var config struct {
		Key string `json:"linear_key"`
	}
	if err != nil || json.Unmarshal(data, &config) != nil {
		return
	}
	input := linearDraft(d, j.sha)
	input.Key = config.Key
	input.Destination = team
	if !input.valid() {
		slog.Warn("invalid automatic Linear draft", "run", j.id)
		return
	}
	target := issueTarget{analysisJob: j.analysisJob, automation: j.settings}
	if _, _, err = h.sendIssue(ctx, target, input); err != nil {
		slog.Warn("automatic Linear publication skipped or failed", "run", j.id)
	}
}

func linearDraft(d diagnosis, sha string) issueRequest {
	clean := func(v string) string {
		return strings.NewReplacer("@", "＠", "<", "‹", ">", "›", "[", "［", "]", "］", "`", "ˋ", "\n", " ", "\r", " ").Replace(v)
	}
	title := []rune(clean(d.Hypothesis))
	if len(title) > 110 {
		title = title[:110]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Sentry investigation (%s confidence)\n\n%s\n\n## Observations\n", clean(d.Confidence), clean(d.Hypothesis))
	for _, v := range d.Evidence {
		fmt.Fprintf(&b, "- %s\n", clean(v))
	}
	fmt.Fprintf(&b, "\n## Source at %s\n", sha)
	for _, r := range d.References {
		fmt.Fprintf(&b, "- %s:%d\n", clean(r.Path), r.Line)
	}
	b.WriteString("\n## Suggested reproduction steps (untested)\n")
	for i, v := range d.Steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, clean(v))
	}
	fmt.Fprintf(&b, "\n## Suggested fix\n%s", clean(d.Fix))
	return issueRequest{Provider: "linear", Approved: true, Title: "[Sentry] " + string(title), Body: b.String()}
}
