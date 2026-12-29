# /// script
# requires-python = ">=3.11"
# dependencies = ["playwright==1.66.1"]
# ///
"""Run the built client against an isolated, in-memory checkout incident."""

import argparse
import os
import shutil
from pathlib import Path
from time import monotonic
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

DIST = Path(__file__).resolve().parents[1] / "apps/web/dist"
ORIGIN = "http://signalops.test"
REPO = "northstar/checkout"
SHA = "49d9e1f0b01c973fc94ded8abcd00fdec1185b20"
SCENES = {"normal": "Full evidence", "offline": "MCP offline",
          "timeout": "Worker timeout", "quota": "Budget spent"}
BAR = """
<nav aria-label="Rehearsal" style="position:sticky;top:0;z-index:50;display:flex;
flex-wrap:wrap;gap:8px;align-items:center;padding:10px 4%;background:#102d25;
color:white;font:14px system-ui">
<strong style="color:#ffda80;margin-right:auto">REHEARSAL · SIMULATED DATA</strong>
<select aria-label="Scenario" style="background:white;color:#102d25;padding:6px;border-radius:4px"
 onchange="location.href='/?scene='+this.value+'#incidents'">{options}</select>
<button style="padding:6px 12px;border:1px solid #8faea6;border-radius:4px;cursor:pointer"
 onclick="if(location.hash!=='#incidents') location.hash='incidents'; location.reload()">Reset demo</button></nav>
"""
SOURCE = """package checkout

func reserve(ctx context.Context, db *sql.DB) error {
    conn, err := db.Conn(ctx)
    if err != nil { return err }
    if cartExpired(ctx) { return ErrExpired }
    defer conn.Close()
    return holdInventory(ctx, conn)
}"""


def at(clock):
    return f"2026-12-01T{clock}Z"


def incident():
    metadata = dict(service="checkout", environment="production", release="v2.14.0",
                    endpoint="POST /checkout")
    groups = [
        dict(id="orders", title="Checkout returned 504 after 5 seconds", kind="generic",
             project="API gateway", severity="critical", occurrences=37, full_name=REPO,
             observed_at=at("14:07:20"), metadata=metadata, match_reason="First report"),
        dict(id="cart", title="Payment confirmation stalled on mobile", kind="posthog",
             project="Storefront", severity="error", occurrences=12, full_name=REPO,
             observed_at=at("14:08:15"), metadata=metadata,
             match_reason="90/100 · service, environment, release and endpoint"),
    ]
    return dict(policy=dict(enabled=True, minutes=30, threshold=75, reopen=True,
                            cross_environment=False, cross_repository=False, ai_review=False),
                items=[dict(id="checkout", status="open", severity="critical", sources=2,
                            groups=2, deliveries=49, latest=groups[-1]["observed_at"],
                            timeline=groups)])


def report(online):
    evidence = ["The gateway recorded 37 checkout timeouts.",
                "Expired carts return before the connection cleanup is registered."]
    supplied = []
    citations = []
    if online:
        evidence.append("The pool was saturated during the checkout failures.")
        supplied.append(dict(id="mcp-1", provider="MCP · pool_metrics",
                             title="40/40 connections in use · 83 waiting",
                             observed_at=at("14:07:11"), reason="Same service and environment"))
        citations.append(dict(id="mcp-1", observation=3))
    return dict(evidence=evidence, references=[dict(path="reserve.go", line=6, observation=2),
                                              dict(path="reserve.go", line=7, observation=2)],
                gather=dict(found=len(supplied), supplied=supplied), signal_citations=citations,
                hypothesis=("Expired carts may exhaust the connection pool." if online else
                            "Expired carts may leak connections. Pool saturation is unconfirmed."),
                confidence="medium" if online else "low",
                steps=["Replay expired carts in staging and track active connections.",
                       "Compare with valid carts. A stable pool weakens this hypothesis."],
                fix="Register cleanup immediately after successful acquisition. Repeat the load test.")


def run(number, scene, pending=False):
    failed = scene == "timeout"
    online = scene != "offline"
    minute = 9 + number
    def stamp(second):
        return at(f"14:{minute:02}:{second:02}")

    stages = [("Repository", "Pinned " + SHA[:8]), ("Stored signals", "0 matches")]
    if not pending:
        stages += [("Read-only MCP", "pool_metrics · completed" if online else
                    "Lookup unavailable · continuing with repository evidence"),
                   ("Diagnosis", "Started")]
    return dict(id=f"run-{number}", model="sonnet", automatic=False, created_at=stamp(0),
                started_at=stamp(1), finished_at=None if pending else stamp(45 if failed else 19),
                commit_sha=SHA, memory_sha=SHA,
                timeline=[dict(stage=name, detail=detail, at=stamp(i+2))
                          for i, (name, detail) in enumerate(stages)],
                status="running" if pending else "failed" if failed else "completed",
                failure="timeout" if failed and not pending else None,
                report=None if failed or pending else report(online))


class Demo:
    def __init__(self, scene):
        self.scene = scene
        self.board = incident()
        self.ready = None
        self.history = [run(1, "normal")] if scene in ("timeout", "quota") else []
        self.used = 5 if scene == "quota" else len(self.history)
        user = dict(id="u", name="Mira Patel", login="mira-demo", github_id=1)
        ws = dict(id="w", name="Northstar Commerce", slug="northstar", role="owner",
                  description="Checkout reliability", created_at=at("09:00:00"), updated_at=at("09:00:00"))
        repo = dict(id=99, installation_id=1, full_name=REPO, private=True, default_branch="main",
                    status="active", created_at=at("09:00:00"), updated_at=at("09:00:00"))
        self.views = {
            "/api/auth/me": dict(user=user, csrf_token="rehearsal"),
            "/api/workspaces": dict(workspaces=[ws], active_workspace_id="w"),
            "/api/workspaces/w": dict(**ws, owner=user, repository_count=1, member_count=1),
            "/api/workspaces/w/repositories": dict(repositories=[repo]),
            "/api/workspaces/w/incidents": self.board,
            "/api/workspaces/w/signals": dict(events=[], sources=[]),
        }

    def api(self, route, path):
        method = route.request.method
        if path.endswith("/incidents") and method == "POST":
            body = route.request.post_data_json
            if body["action"] == "status":
                self.board["items"][0]["status"] = body["status"]
                return route.fulfill(json={"id": "checkout"})
        if path.endswith("/investigations"):
            if method == "POST" and self.used < 5 and self.ready is None:
                self.used += 1
                self.history.insert(0, run(self.used, self.scene, pending=True))
                self.ready = monotonic() + 1
                return route.fulfill(status=202, json={"id": self.history[0]["id"]})
            if method == "GET":
                if self.ready is not None and monotonic() >= self.ready:
                    outcome = "normal" if self.scene == "timeout" and self.used > 2 else self.scene
                    self.history[0] = run(self.used, outcome)
                    self.ready = None
                settings = dict(enabled=True, gather=True, mcp_seconds=15, watch="", exa_gateway="",
                                exa_query="", model="sonnet", context_kib=64, timeout=45, daily=5,
                                product="Checkout", instructions="")
                return route.fulfill(json=dict(settings=settings, available=True, monitoring=None,
                                               exa_prefix="demo-", used=self.used, head=SHA,
                                               history=self.history, issues=[]))
        if method == "GET" and path in self.views:
            return route.fulfill(json=self.views[path])
        route.fulfill(status=403, json={"error": "rehearsal_only"})


def serve(route):
    url = urlsplit(route.request.url)
    if route.request.url == f"https://github.com/{REPO}/blob/{SHA}/reserve.go":
        lines = "\n".join(f"{i:2}  {line}" for i, line in enumerate(SOURCE.splitlines(), 1))
        return route.fulfill(content_type="text/plain", body=f"SIMULATED SOURCE · {SHA}\n\n{lines}")
    if f"{url.scheme}://{url.netloc}" != ORIGIN:
        return route.abort()
    if url.path == "/":
        scene = parse_qs(url.query).get("scene", ["normal"])[0]
        if scene not in SCENES:
            return route.abort()
        serve.demo = Demo(scene)
        options = "".join(f'<option value="{key}" {"selected" if key == scene else ""}>{label}</option>'
                          for key, label in SCENES.items())
        html = (DIST / "index.html").read_text().replace("<body>", "<body>" + BAR.format(options=options))
        return route.fulfill(content_type="text/html", body=html)
    if url.path.startswith("/api/"):
        return serve.demo.api(route, url.path)
    asset = (DIST / url.path.lstrip("/")).resolve()
    if asset.is_relative_to(DIST / "assets") and asset.is_file():
        return route.fulfill(path=str(asset))
    route.abort()


def open_incident(page):
    page.get_by_text("View timeline", exact=True).click()
    page.get_by_label("Incident status", exact=True).select_option("investigating")
    page.get_by_text("Investigate incident · " + REPO).first.click()
    page.get_by_text("AI investigation · " + REPO).wait_for()


def check(page):
    for scene in SCENES:
        if scene != "normal":
            with page.expect_navigation():
                page.get_by_label("Scenario").select_option(scene)
        open_incident(page)
        if scene == "quota":
            page.get_by_text("Daily budget reached.", exact=False).wait_for()
            assert page.get_by_text("Investigate again", exact=True).is_disabled()
            assert serve.demo.used == 5
        else:
            label = "Investigate again" if scene == "timeout" else "Run investigation"
            page.get_by_text(label, exact=True).click()
            page.get_by_text("Investigation running…").wait_for()
            if scene == "timeout":
                page.get_by_text("Time limit reached.", exact=False).wait_for()
                page.get_by_text("Open last completed report", exact=False).click()
                page.get_by_text("40/40 connections", exact=False).first.wait_for()
                assert serve.demo.used == 2
                page.get_by_text("Retry investigation", exact=True).click()
                page.get_by_text("Investigation running…").wait_for()
            expect(page.get_by_text("Investigate again", exact=True)).to_be_enabled(timeout=14000)
            if scene == "offline":
                page.get_by_text("Lookup unavailable", exact=False).wait_for()
                page.locator("p").filter(has_text="Pool saturation is unconfirmed.").wait_for()
                assert page.get_by_text("40/40 connections", exact=False).count() == 0
            else:
                page.get_by_text("40/40 connections", exact=False).first.wait_for()
                if scene == "timeout":
                    assert serve.demo.used == 3 and serve.demo.history[0]["status"] == "completed"
            with page.expect_popup() as popup:
                page.get_by_text("reserve.go:6", exact=True).first.click()
            popup.value.get_by_text("SIMULATED SOURCE", exact=False).wait_for()
            popup.value.close()
            page.get_by_text("Review issue draft", exact=True).first.click()
            page.locator("[name=title]").first.wait_for()
            draft = page.locator("[name=body]").first.input_value()
            assert "reserve.go#L6" in draft and "reserve.go#L7" in draft
            page.get_by_label("Incident status", exact=True).select_option("resolved")
            expect(page.get_by_label("Incident status", exact=True)).to_have_value("resolved")
        print("PASS", SCENES[scene], flush=True)
        with page.expect_navigation():
            page.get_by_text("Reset demo", exact=True).click()
        page.get_by_text("View timeline", exact=True).wait_for()
        assert serve.demo.used == Demo(scene).used and serve.demo.board == incident()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    chrome = os.getenv("CHROMIUM_PATH") or shutil.which("google-chrome") or shutil.which("chromium")
    mac = Path("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
    if not chrome and mac.exists():
        chrome = str(mac)
    with sync_playwright() as p:
        browser = p.chromium.launch(executable_path=chrome, headless=args.check)
        context = browser.new_context(service_workers="block", viewport={"width": 1360, "height": 900})
        context.route("**/*", serve)
        page = context.new_page()
        page.set_default_timeout(14000)
        page.goto(ORIGIN + "/#incidents")
        if args.check:
            check(page)
        else:
            print("Rehearsal only. Close the tab to finish.", flush=True)
            page.wait_for_event("close", timeout=0)
        browser.close()


if __name__ == "__main__":
    main()
