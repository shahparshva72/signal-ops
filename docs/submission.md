# SignalOps · Fly.io Hack-mas 2026

**Draft for review.** The [official form](https://docs.google.com/forms/d/e/1FAIpQLSfyfa0GMCBakU0rt54H54aFKYaVroS7R0yL96fNtbItREuRxg/viewform) closes January 1, 2027 at 11:59 PM Pacific, which is January 2 at 1:29 PM in India. The [event rules](https://fly.io/hackmas/) require a project built during Hack-mas, an agent on Sprites, at least one Sprites connector and a public post with a short demo tagging @flydotio.

## Form copy

**Agent name**

SignalOps

**What does your agent do?**

SignalOps investigates production alerts for the engineer on call. It groups related symptoms, checks the code at a pinned GitHub commit, and drafts a testable explanation with source links and a proposed fix for human review.

**Sprites connectors**

Choose only the lines confirmed by a live gateway run. Remove these instructions before pasting.

- Exa via Fly Sprites runs a fixed public search in a separate Sprite. The report labels the results as background.
- Pinecone via Fly Sprites reranks earlier incident titles so the agent can compare the current failure with relevant past investigations.

**Public code**

[github.com/shahparshva72/signal-ops](https://github.com/shahparshva72/signal-ops)

**Public demo URL**

Pending. Add the public recording or hosted demo after checking access in a signed-out browser.

**Social post URL**

Pending. Add the permalink to the approved post with the short demo and @flydotio tag.

**Optional note for judges**

Try the checkout rehearsal with MCP offline. The report still points to the return before connection cleanup, but it withdraws the claim that the pool was full. You can also reopen a previous report after a timeout without using another investigation run.

Enter your name, email and Fly account email if different directly in the form. Keep personal details out of this file.

## Social draft

> Checkout is timing out. Which line would you check first? I built SignalOps for @flydotio Hack-mas. It connects alerts to a pinned commit, shows what evidence is missing, and drafts an issue for review. Watch the checkout investigation ↓

Attach the short demo or add its public URL. Choose one of the platforms listed in the [rules](https://fly.io/hackmas/). Save the permalink after publication.

## Live evidence checklist

- [ ] Use a trusted, signed-in workspace and a private test repository. Complete repository analysis. Record the revision privately.
- [ ] Run a real investigation on a Sprite. Confirm the report, timeline and cited line against the pinned revision. Verify an approved read-only MCP lookup separately.
- [ ] Verify at least one official gateway path below. A simulated MCP response, direct Pinecone request or local fallback cannot confirm a Sprites connector.
  - **[Exa](guide.md#optional-exa-search-through-the-fly-sprites-connector)** — use an approved public query. Confirm the live report shows returned links under **Exa · external background**. Check whether context limits withheld the results.
  - **[Pinecone](guide.md#persistent-incident-memory)** — prepare a prior completed incident and a distinct current one. Choose gateway recall. Confirm **Incident memory · Pinecone via Sprites** and supplied prior reports. Reject a local fallback as proof.
- [ ] Capture a sanitized clip of the verified path. Hide account identifiers, private code, gateway URLs, tokens and customer data. Keep the rehearsal label visible on simulated footage.
- [ ] Confirm the reviewed public revision includes the demo and the links in the README work from that revision. Run `pnpm demo --check` from a fresh checkout.
- [ ] Review the [script](demo-script.md), captions and final recording. Verify the public demo opens without login. A localhost address cannot serve as the public demo.
- [ ] Obtain explicit approval before posting or submitting. Check the public post link, complete the required fields and save the submission confirmation privately.
