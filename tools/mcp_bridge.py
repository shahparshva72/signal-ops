# /// script
# requires-python = ">=3.11"
# dependencies = ["mcp==1.30.0", "httpx>=0.27,<1"]
# ///
"""One read-only MCP tool call per invocation. Schedule externally if desired."""

import asyncio
import json
import os
import sys
from contextlib import AsyncExitStack
from pathlib import Path
from urllib.parse import urlsplit

import httpx
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from mcp.client.streamable_http import streamable_http_client


def endpoint(value):
    url = urlsplit(value)
    local = url.hostname in {"localhost", "127.0.0.1", "::1"}
    if not url.hostname or url.username or url.password or url.fragment:
        raise ValueError("invalid endpoint")
    if url.scheme != "https" and not (local and url.scheme == "http"):
        raise ValueError("use HTTPS outside localhost")
    return value


def lookup(obj, path):
    if path:
        for key in path.split("."):
            obj = obj[int(key)] if isinstance(obj, list) else obj[key]
    return obj


def normalize(data, config):
    rows = lookup(data, config.get("items", ""))
    if not isinstance(rows, list):
        rows = [rows]
    if len(rows) > 100:
        raise ValueError("limit the tool to 100 records")
    fields = config.get("fields", {"id": "id", "title": "title"})
    if (
        not {"id", "title"}
        <= fields.keys()
        <= {
            "id",
            "title",
            "severity",
            "fingerprint",
            "service",
            "environment",
            "release",
            "trace_id",
            "endpoint",
            "error_type",
            "timestamp",
            "attributes",
        }
    ):
        raise ValueError("invalid field mapping")
    events = []
    for row in rows:
        event = {}
        for name, path in fields.items():
            try:
                value = lookup(row, path)
            except (KeyError, IndexError, TypeError, ValueError):
                value = None
            # Records often lack optional metadata. Only id and title are required.
            if name not in ("id", "title") and (value is None or value == ""):
                continue
            if name == "attributes":
                if (
                    not isinstance(value, dict)
                    or len(value) > 12
                    or not all(isinstance(v, str) for v in value.values())
                ):
                    raise ValueError("expected a small string map")
                event[name] = value
                continue
            if not isinstance(value, (str, int)) or not str(value).strip():
                raise ValueError("expected scalar field")
            event[name] = str(value)
        events.append(event)
    return events


async def collect(config, *, discover=False):
    async with AsyncExitStack() as stack:
        if "url" in config:
            headers = {}
            if token := os.getenv("MCP_TOKEN"):
                headers["Authorization"] = "Bearer " + token
            http = await stack.enter_async_context(
                httpx.AsyncClient(headers=headers, follow_redirects=False, timeout=30)
            )
            streams = await stack.enter_async_context(
                streamable_http_client(endpoint(config["url"]), http_client=http)
            )
        else:
            # Only the local operator supplies the command and environment.
            env = {key: os.environ[key] for key in config.get("pass_env", [])}
            if "SIGNALOPS_TOKEN" in env:
                raise ValueError("do not forward the ingestion token")
            server = StdioServerParameters(
                command=config["command"], args=config.get("args", []), env=env
            )
            streams = await stack.enter_async_context(stdio_client(server))
        session = await stack.enter_async_context(ClientSession(streams[0], streams[1]))
        await session.initialize()
        if discover or config.get("require_read_only"):
            names = []
            cursor = None
            for _ in range(10):
                page = await session.list_tools(cursor=cursor)
                names.extend(page.tools)
                cursor = page.nextCursor
                if not cursor:
                    break
            else:
                raise ValueError("tool catalog exceeds ten pages")
            if discover:
                return [tool.name for tool in names]
            matches = [tool.annotations for tool in names if tool.name == config["tool"]]
            if (len(matches) != 1 or matches[0] is None
                    or matches[0].readOnlyHint is not True
                    or matches[0].destructiveHint is True):
                raise ValueError("requires one explicitly read-only tool")
        result = await session.call_tool(config["tool"], config.get("arguments", {}))
        if result.isError:
            raise RuntimeError("tool failed")
        data = result.structuredContent
        if data is None:
            chunks = [c.text for c in result.content if c.type == "text"]
            if len(chunks) != 1:
                raise ValueError("expected one JSON response")
            data = json.loads(chunks[0])
        return normalize(data, config)


async def run(config):
    url = endpoint(os.environ["SIGNALOPS_URL"])
    headers = {"Authorization": "Bearer " + os.environ["SIGNALOPS_TOKEN"]}
    events = await asyncio.wait_for(collect(config), timeout=90)
    async with httpx.AsyncClient(timeout=15, follow_redirects=False) as http:
        for event in events:
            response = await http.post(url, json=event, headers=headers)
            response.raise_for_status()
    return len(events)


if __name__ == "__main__":
    try:
        count = asyncio.run(run(json.loads(Path(sys.argv[1]).read_text())))
    except Exception as exc:
        sys.exit(
            f"Bridge failed ({type(exc).__name__}). Check configuration and connectivity."
        )
    print(f"Delivered {count} records, including any retries.")
