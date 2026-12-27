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
    posts = []
    reject = True

    def route(r):
        path = r.request.url.split("test.local")[-1].split("#")[0]
        if path.startswith("/api/"):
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
        view["enabled"] = False
        view["binding"].update(tool="alerts", next="2026-12-30T00:00:00Z")
        page.get_by_text("Refresh runs", exact=True).click()
        page.get_by_text("Run now", exact=True).wait_for()
        assert page.get_by_text("Run now", exact=True).is_disabled()
        assert page.get_by_text("Update schedule", exact=True).is_disabled()
        assert page.get_by_text("Pause future runs", exact=True).is_enabled()
        assert len(posts) == 3
        print(
            "Rejected create and replacement kept both drafts. Successful create reset the form."
        )
    finally:
        browser.close()
