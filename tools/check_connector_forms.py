"""Exercise built integration forms in Chromium with mocked API responses."""

from playwright.sync_api import sync_playwright
from pathlib import Path
import os


root = Path("apps/web/dist")
with sync_playwright() as p:
    browser = p.chromium.launch(executable_path=os.getenv("CHROMIUM_PATH"))
    page = browser.new_page()
    page.set_default_timeout(3500)
    user = dict(id="u", name="User", login="alice", github_id=1)
    ws = dict(
        id="w",
        name="Test",
        slug="test",
        role="owner",
        description="",
        created_at="2026-12-01",
        updated_at="2026-12-01",
    )
    repo = dict(
        id=99,
        installation_id=1,
        full_name="team/api",
        private=True,
        default_branch="main",
        status="active",
        created_at="2026-12-01",
        updated_at="2026-12-01",
    )
    feed = dict(sources=[], events=[])
    view = dict(
        enabled=True,
        profiles=[],
        binding=dict(
            profile="workspace:https",
            tools=["alerts"],
            tool="",
            minutes=0,
            next=None,
            runs=[],
        ),
    )
    items = {
        "/auth/me": dict(user=user, csrf_token="test"),
        "/workspaces": dict(workspaces=[ws], active_workspace_id="w"),
        "/workspaces/w": dict(**ws, owner=user, repository_count=1, member_count=1),
        "/workspaces/w/repositories": dict(repositories=[repo]),
        "/workspaces/w/signals": feed,
        "/workspaces/w/sources/s/mcp": view,
    }
    items["/workspaces/w/mcp-policy"] = dict(
        enabled=True,
        operator=True,
        policy=dict(
            hosts=["mcp.example.org"],
            packages=[],
            sources=5,
            daily=100,
            global_daily=1000,
        ),
    )
    investigation = dict(
        settings=dict(
            enabled=False,
            watch="", exa_gateway="", exa_query="",
            model="haiku",
            context_kib=64,
            daily=10,
            timeout=180,
            product="",
            instructions="",
        ),
        available=True,
        monitoring=None, exa_prefix="so-exa-example-", pinecone_prefix="so-pc-example-",
        used=0,
        head="a" * 40,
        history=[],
        issues=[],
    )
    posts = []
    reject = True

    group = dict(
        id="e",
        title="Checkout timeout",
        severity="error",
        kind="mcp",
        project="alerts",
        full_name="team/api",
        observed_at="2026-12-01T10:00:00Z",
        occurrences=2,
        match_reason="75/100 · service, endpoint",
        metadata=dict(service="orders"),
    )
    board = dict(
        policy=dict(
            enabled=True,
            minutes=30,
            threshold=75,
            reopen=True,
            cross_environment=False,
            cross_repository=False,
            ai_review=False,
        ),
        items=[
            dict(
                id="i",
                status="open",
                severity="error",
                sources=1,
                groups=1,
                deliveries=2,
                latest=group["observed_at"],
                timeline=[group],
            )
        ],
    )

    def route(r):
        path = r.request.url.split("test.local")[-1].split("#")[0]
        if path.startswith("/api/"):
            if path.endswith("/investigations/j/issues"):
                body = r.request.post_data_json
                assert body["approved"] and body["destination"] == "team/api"
                assert body["title"] == "Reviewed checkout failure"
                assert "Database timeout" in body["body"]
                investigation["issues"] = [
                    dict(
                        provider="github",
                        destination="team/api",
                        url="https://github.com/team/api/issues/1",
                        pending=False,
                    )
                ]
                r.fulfill(status=201, json={"url": "https://github.com/team/api/issues/1"})
                return
            if path.endswith("/incidents"):
                if r.request.method == "POST":
                    body = r.request.post_data_json
                    if body["action"] == "settings":
                        board["policy"] = body["policy"]
                    else:
                        board["items"][0]["status"] = body["status"]
                    r.fulfill(json={"id": "i"})
                else:
                    r.fulfill(json=board)
                return
            if path.endswith("/investigations") or path.endswith(
                "/investigations?incident=i"
            ):
                if r.request.method == "PUT":
                    sent = r.request.post_data_json
                    if "recall" in sent:
                        investigation["recall"] = sent["recall"]["mode"]
                        r.fulfill(json={"id": "e"})
                        return
                    if bool(sent["exa_gateway"]) != bool(sent["exa_query"]):
                        r.fulfill(status=400, json={"error": "invalid_exa_settings"})
                        return
                    investigation["settings"] = sent
                    r.fulfill(json={"id": "e"})
                elif r.request.method == "POST":
                    investigation.update(
                        used=1,
                        history=[
                            dict(
                                id="j",
                                automatic=False,
                                model="sonnet",
                                created_at="2026-12-01",
                                commit_sha="a" * 40,
                                memory_sha="b" * 40,
                                status="queued",
                                failure=None,
                                report=None,
                            )
                        ],
                    )
                    r.fulfill(status=202, json={"id": "j"})
                else:
                    r.fulfill(json=investigation)
                return
            if r.request.method == "POST":
                body = r.request.post_data_json
                posts.append(body)
                if reject:
                    r.fulfill(status=400, json={"error": "mcp_config"})
                    return
                if path.endswith("/sources"):
                    feed["sources"].append(
                        dict(
                            kind="mcp",
                            id="s",
                            full_name="team/api",
                            project="alerts",
                            status="active",
                        )
                    )
                else:
                    view["binding"].update(
                        tool="alerts", minutes=body.get("minutes", 0)
                    )
                r.fulfill(json={"id": "s"})
            else:
                r.fulfill(json=items.get(path[4:], {}))
        else:
            f = root / (path.lstrip("/") or "index.html")
            if f.is_file():
                r.fulfill(path=str(f))
            else:
                r.abort()

    page.route("**/*", route)
    page.on("dialog", lambda d: d.accept())
    page.on("pageerror", lambda err: print(err))
    page.goto("http://test.local/#integrations")
    try:
        page.get_by_text("Custom MCP server", exact=True).click()
        page.fill("[name=project]", "alerts")
        page.fill("[name=endpoint]", "https://mcp.example.org/mcp")
        page.fill("[name=token]", "dummy")
        page.get_by_text("Connect and discover tools").click()
        page.get_by_role("alert").first.wait_for()
        assert page.input_value("[name=project]") == "alerts"
        assert page.input_value("[name=endpoint]") == "https://mcp.example.org/mcp"
        assert page.input_value("[name=token]") == "dummy"
        reject = False
        page.get_by_text("Connect and discover tools").click()
        page.get_by_text("Replace connection").click()
        assert page.input_value("[name=project]") == ""
        panel = page.locator("form").filter(
            has_text="Test connection and discover tools"
        )
        panel.locator("[name=endpoint]").fill("https://second.example.org/mcp")
        panel.locator("[name=token]").fill("dummy2")
        reject = True
        panel.get_by_text("Test connection and discover tools").click()
        page.get_by_role("alert").first.wait_for()
        assert (
            panel.locator("[name=endpoint]").input_value()
            == "https://second.example.org/mcp"
        )
        assert panel.locator("[name=token]").input_value() == "dummy2"
        assert len(posts) == 3
        reject = False
        page.get_by_text("Select tool and replace settings", exact=True).click()
        page.select_option("[name=tool]", "alerts")
        page.fill("[name=evidence_service]", "checkout")
        page.fill("[name=evidence_environment]", "demo")
        page.fill("[name=fields]", '{"id":"id","title":"title","service":"service","environment":"environment","timestamp":"timestamp"}')
        page.check("[name=approved]")
        page.get_by_text("Save monitoring settings", exact=True).click()
        page.get_by_text("Run now", exact=True).wait_for()
        assert posts[-1]["evidence_service"] == "checkout"
        assert posts[-1]["evidence_environment"] == "demo"
        view["enabled"] = False
        view["binding"].update(tool="alerts", next="2026-12-30T00:00:00Z")
        page.get_by_text("Refresh runs", exact=True).click()
        page.get_by_text("Run now", exact=True).wait_for()
        assert page.get_by_text("Run now", exact=True).is_disabled()
        assert page.get_by_text("Update schedule", exact=True).is_disabled()
        assert page.get_by_text("Pause future runs", exact=True).is_enabled()
        assert len(posts) == 4
        print(
            "Rejected create and replacement kept both drafts. Successful create reset the form."
        )
        feed["events"] = [
            dict(
                id="e",
                source_id="s",
                severity="error",
                title="Checkout timeout",
                occurrences=3,
                first_seen="2026-12-01",
                last_seen="2026-12-01",
                investigated_at=None,
            )
        ]
        page.goto("http://test.local/#signals")
        page.reload()
        page.get_by_text("AI investigation", exact=True).click()
        run = page.get_by_text("Run investigation", exact=True)
        run.wait_for()
        assert run.is_disabled()
        page.get_by_text("My incident memory · Off", exact=True).click()
        page.locator("select[name=mode]").select_option("pinecone")
        page.locator("input[name=key][type=password]").fill("test-canary")
        page.get_by_text("Save my memory preferences", exact=True).click()
        page.get_by_text("My incident memory · Pinecone", exact=True).wait_for()
        assert not page.locator("input[name=key][type=password]").input_value()
        assert run.is_disabled()
        page.get_by_text("My incident memory · Pinecone", exact=True).click()
        page.locator("select[name=mode]").select_option("sprites")
        assert not page.locator("input[name=key][type=password]").count()
        page.locator("input[name=gateway]").fill("http://sprite.internal/v1/gateway/pinecone/conn_test")
        page.get_by_text("Save my memory preferences", exact=True).click()
        page.get_by_text("My incident memory · Pinecone via Sprites", exact=True).wait_for()
        watch = page.locator("[name=watch]")
        assert watch.input_value() == ""
        assert watch.locator("option").all_inner_texts() == [
            "Off · manual only",
            "Critical incidents",
            "Error and critical incidents",
        ]
        # Monitoring needs AI: a level chosen with AI off is saved as off.
        watch.select_option("critical")
        page.get_by_text("Save investigation settings").click()
        run.wait_for()
        assert investigation["settings"]["watch"] == ""
        assert not investigation["settings"]["enabled"]
        assert not page.get_by_text("Always on").count()
        page.check("[name=enabled]")
        page.check("[name=gather]")
        page.fill("[name=mcp_seconds]", "15")
        page.select_option("[name=watch]", "error")
        page.select_option("[name=model]", "sonnet")
        page.get_by_text("Save investigation settings").click()
        page.get_by_text("Always on · sonnet").wait_for()
        assert investigation["settings"]["watch"] == "error"
        assert investigation["settings"]["gather"]
        assert investigation["settings"]["mcp_seconds"] == 15
        # Exa is off until both fields are saved. A refused save says why and keeps the input.
        page.get_by_text("Investigation settings", exact=True).click()
        gateway = page.locator("[name=exa_gateway]")
        assert gateway.input_value() == "" and page.locator("[name=exa_query]").input_value() == ""
        page.get_by_text("so-exa-example-", exact=True).wait_for()
        gateway.fill(" http://sprite.internal/v1/gateway/exa/" + "c" * 120 + "/search ")
        page.get_by_text("Save investigation settings").click()
        page.get_by_text("Exa search needs both the gateway URL").wait_for()
        assert gateway.input_value().strip().endswith("/search")
        assert investigation["settings"]["exa_gateway"] == ""
        page.fill("[name=exa_query]", "  public pool docs ")
        page.get_by_text("Save investigation settings").click()
        page.get_by_text("Always on · sonnet").wait_for()
        assert investigation["settings"]["exa_gateway"] == "http://sprite.internal/v1/gateway/exa/" + "c" * 120
        assert investigation["settings"]["exa_query"] == "public pool docs"
        # The settings form, with a long gateway URL, fits a phone without scrolling sideways.
        page.set_viewport_size({"width": 390, "height": 800})
        page.evaluate("[...document.querySelectorAll('details')].find(d => d.textContent.startsWith('Investigation settings')).open = true")
        page.locator("[name=watch]").wait_for()
        assert "c" * 120 in page.locator("[name=exa_gateway]").input_value()
        assert page.evaluate(
            "document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('main form *')].every(e => e.getBoundingClientRect().right <= innerWidth + 1)"
        )
        page.evaluate("[...document.querySelectorAll('details')].find(d => d.textContent.startsWith('Investigation settings')).open = false")
        page.set_viewport_size({"width": 1280, "height": 720})
        run.click()
        page.get_by_text("Investigation queued…").wait_for()
        assert investigation["settings"]["model"] == "sonnet"
        investigation["history"][0].update(
            status="completed",
            timeline=[dict(stage="Read-only MCP", detail="alerts · completed", at="2026-12-28T12:00:01Z")],
            report=dict(
                gather=dict(found=1,supplied=[dict(id="s",provider="grafana",observed_at="2026-12-28T12:00:00Z",title="Pool capacity exhausted",reason="Same trace")]),
                recall=dict(mode="unavailable", sources=[]),
                hypothesis="Database timeout",
                confidence="low",
                steps=["Start checkout"],
                fix="Check connection pool",
                evidence=["Three deliveries"],
                references=[dict(path="main.go", line=2, observation=1)],
                signal_citations=[dict(observation=1, id="s")],
            ),
        )
        page.get_by_text("Refresh history").click()
        page.get_by_text("Database timeout",exact=True).wait_for()
        page.get_by_text("Incident memory · Lookup unavailable", exact=True).wait_for()
        page.get_by_text("Pool capacity exhausted",exact=True).wait_for()
        fact = page.get_by_role("listitem").filter(has_text="Three deliveries").first
        fact.get_by_text("main.go:2").wait_for()
        fact.get_by_text("grafana", exact=True).wait_for()
        page.get_by_text("Investigation timeline",exact=True).wait_for()
        page.get_by_text("Read-only MCP",exact=True).wait_for()
        # A report shows its search outcome: links, none found, or a failed search.
        assert not page.get_by_text("Exa · external background").count()
        long_url = "https://docs.example.org/" + "a" * 200
        for exa, expected in (
            (None, "Search unavailable. Check Fly connector access."),
            ([], "No usable search results."),
            ([dict(title="Pooling guide", url=long_url)], "Pooling guide · " + long_url),
        ):
            investigation["history"][0]["report"]["exa"] = exa
            page.get_by_text("Refresh history").click()
            page.get_by_text(expected, exact=True).wait_for()
        omitted = page.get_by_text("These results exceeded the context limit. Claude did not receive them.", exact=True)
        assert not omitted.count()
        investigation["history"][0]["report"]["exa_omitted"] = True
        page.get_by_text("Refresh history").click()
        omitted.wait_for()
        link = page.get_by_text("Pooling guide · " + long_url, exact=True)
        assert link.get_attribute("href") == long_url and link.get_attribute("rel") == "noreferrer"
        page.set_viewport_size({"width": 390, "height": 800})
        assert page.evaluate(
            "document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('main a[target=_blank]')].every(e => e.getBoundingClientRect().right <= innerWidth + 1)"
        )
        page.set_viewport_size({"width": 1280, "height": 720})
        page.get_by_text("Memory is from a different revision.").wait_for()
        assert (
            page.get_by_text("main.go:2").get_attribute("href")
            == "https://github.com/team/api/blob/" + "a" * 40 + "/main.go#L2"
        )
        page.get_by_text("Review issue draft").click()
        page.check("[name=approved]")
        page.fill("[name=title]", "Reviewed checkout failure")
        assert not page.is_checked("[name=approved]")
        page.check("[name=approved]")
        page.get_by_text("Publish issue", exact=True).click()
        page.get_by_text("View published issue", exact=False).wait_for()
        page.get_by_label("Existing publications").get_by_role("link").wait_for()
        assert page.input_value("[name=title]") == "Reviewed checkout failure"
        print("Investigation, always-on settings, draft edits, approval and mocked publication passed.")
        investigation["history"].insert(0, dict(
            investigation["history"][0], id="retry", status="failed", failure="timeout", report=None,
        ))
        page.get_by_text("Refresh history").click()
        page.get_by_text("Time limit reached.", exact=False).wait_for()
        page.get_by_role("button", name="Open last completed report").click()
        page.get_by_text("Database timeout", exact=True).wait_for()
        assert investigation["used"] == 1 and len(investigation["history"]) == 2
        print("Observation citations and no-cost recovery passed.")
        page.goto("http://test.local/#incidents")
        page.get_by_text("Correlation settings", exact=True).click()
        page.fill("[name=threshold]", "90")
        page.get_by_text("Save correlation settings").click()
        page.get_by_text("Changes saved.").wait_for()
        assert board["policy"]["threshold"] == 90
        page.get_by_text("View timeline", exact=True).click()
        page.get_by_text("Grouping reason", exact=False).wait_for()
        page.get_by_label("Incident status", exact=True).select_option("investigating")
        page.get_by_text("investigating", exact=True).filter(
            visible=True
        ).first.wait_for()
        page.get_by_text("Investigate incident · team/api").click()
        page.get_by_text("AI investigation · team/api").wait_for()
        assert board["items"][0]["status"] == "investigating"
        print("Incident settings, timeline, status and investigation panel passed.")
    finally:
        browser.close()
