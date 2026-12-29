package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"time"
)

func (h *Handler) publishLinearReport(parent context.Context, j investigationJob, settings investigationSettings, report []byte) {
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
	var provider string
	err = h.service.store.db.QueryRow(ctx, `SELECT s.kind FROM investigations i
 JOIN signals e ON e.workspace_id=i.workspace_id AND e.id=i.signal_id
 JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.automatic AND s.repository_id=$3`, j.workspace, j.id, j.repo).Scan(&provider)
	if err != nil || (provider != "sentry" && !settings.LinearAll) {
		return
	}
	input := linearDraft(d, j.sha, provider)
	input.Key = config.Key
	input.Destination = settings.LinearTeam
	if !input.valid() {
		slog.Warn("invalid automatic Linear draft", "run", j.id)
		return
	}
	target := issueTarget{analysisJob: j.analysisJob, automation: j.settings, linearAll: settings.LinearAll}
	if _, _, err = h.sendIssue(ctx, target, input); err != nil {
		slog.Warn("automatic Linear publication skipped or failed", "run", j.id)
	}
}

func linearDraft(d diagnosis, sha, provider string) issueRequest {
	clean := func(v string) string {
		return strings.NewReplacer("@", "＠", "<", "‹", ">", "›", "[", "［", "]", "］", "`", "ˋ", "\n", " ", "\r", " ").Replace(v)
	}
	title := d.Title
	if title == "" {
		title = "Investigate " + provider + " failure"
		if len(d.References) > 0 {
			file := path.Base(d.References[0].Path)
			if len(file) <= 48 {
				title += " in " + clean(file)
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## %s investigation (%s confidence)\n\n%s\n\n## Observations\n", provider, clean(d.Confidence), clean(d.Hypothesis))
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
	return issueRequest{Provider: "linear", Approved: true, Title: clean(title), Body: b.String()}
}
