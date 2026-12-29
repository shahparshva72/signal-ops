# SignalOps in 90 seconds

**Audience** · A developer who has just been paged.

**Story** · One early return could explain a checkout outage. Show how to check it and what changes when evidence is unavailable.

## Before recording

Run `pnpm demo --check`, then `pnpm demo`. Choose **Full evidence**. Keep the rehearsal banner visible throughout the simulated incident. Record the browser window at a readable zoom. Prepare the offline report and [architecture diagram](architecture.md) as separate shots. For a widescreen frame, zoom the [PNG](architecture.png) to the four evidence paths and pan down to the diagnosis Sprite. Trim polling delays.

Reserve the connector shot for a [verified live run](submission.md#live-evidence-checklist). Choose one of the two voiceovers below. Avoid recording a private repository screen. Crop the live shot to the safe report section and identify the clip as a separate investigation.

## Shot list and narration

| Time  | Picture                                                                                                                              | Voiceover                                                                                                                                                                                 |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 00–10 | Open **View timeline**. Hold on the two groups and delivery counts.                                                                  | “Checkout is failing. The gateway logged thirty-seven timeouts. Twelve payment confirmations stalled. In this simulated incident, where would you look first?”                            |
| 10–21 | Expand **Signal metadata**. Point to checkout, production and release v2.14.0. Set status to investigating.                          | “SignalOps groups both symptoms around the same checkout release. I can start an investigation here, or let a critical incident trigger one automatically.”                               |
| 21–33 | Click **Investigate incident**, then **Run investigation**. Cut to the live architecture diagram and highlight the diagnosis Sprite. | “In a live run, the worker checks access and budget, pins the GitHub revision, and sends selected evidence to Claude Code on a disposable Fly Sprite.”                                    |
| 33–45 | Show the separate live connector clip. Overlay the verified connector name.                                                          | Use one connector line below.                                                                                                                                                             |
| 45–61 | Return to the labeled rehearsal. Highlight **40/40**, then open **reserve.go:6** and point to lines 6 and 7.                         | “Back in checkout, all forty connections are busy. Here’s the clue. An expired cart returns on line six. Cleanup gets registered on line seven. That path could leave a connection open.” |
| 61–72 | Cut to the **MCP offline** result. Hold on the missing lookup and low confidence.                                                    | “Take away the pool metric. The code still looks suspicious, but now the agent can’t confirm saturation. That changes how much I trust the diagnosis.”                                    |
| 72–84 | Return to **Full evidence**. Show suggested steps and expand **Review issue draft**. Keep approval unchecked.                        | “I’d replay expired and valid carts in staging. If the pool stays healthy, I’d reconsider. The draft includes the source links, and publication waits for my approval.”                   |
| 84–90 | End card with SignalOps, the public repository and `pnpm demo`.                                                                      | “That’s SignalOps. Start with an alert. Leave with a hypothesis you can check.”                                                                                                           |

## Connector shot · choose one

**Exa** — Show the returned public links under external background.

“This separate live run uses Fly’s Exa connector. A dedicated Sprite searches a fixed public query. The results are labeled as background.”

**Pinecone** — Show **Incident memory · Pinecone via Sprites** and the earlier reports supplied.

“This separate live run uses Fly’s Pinecone connector to rank earlier incident titles. The agent can compare past fixes against today’s code.”

## Backup takes

- **Live connector proof unavailable** — Keep the architecture diagram onscreen. Say “This diagram shows the optional gateway paths. The checkout rehearsal simulates provider responses.” Mark this cut as a rehearsal and leave the live checklist open.
- **Worker timeout** — Replace the offline segment with **Worker timeout → Investigate again → Open last completed report**. Say “The worker timed out. I can check the last report and its revision before spending another run.”
- **Budget spent** — Show the disabled action and previous report. Say “Today’s allowance is gone. I can still review existing evidence while new runs are blocked.”

Finish with captions. Check that the viewer can read both source lines, distinguish simulated and live shots, and open the public code and demo links.
