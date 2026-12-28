import asyncio
import os
import sys
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

from mcp_bridge import collect, endpoint, normalize


class BridgeTest(unittest.TestCase):
    def test_mapping(self):
        config = {
            "items": "payload.rows",
            "fields": {"id": "key", "title": "detail.name"},
        }
        data = {
            "payload": {
                "rows": [{"key": 42, "detail": {"name": "failure", "secret": "x"}}]
            }
        }
        self.assertEqual(normalize(data, config), [{"id": "42", "title": "failure"}])
        with self.assertRaises(ValueError):
            normalize([{}] * 101, {})
        with self.assertRaises(ValueError):
            endpoint("http://example.org")

    def test_incident_fields(self):
        fields = {
            "id": "key",
            "title": "name",
            "trace_id": "detail.trace",
            "attributes": "tags",
            "timestamp": "time",
        }
        row = {
            "key": "a",
            "name": "timeout",
            "detail": {"trace": "abc", "secret": "omit"},
            "tags": {"zone": "west"},
            "time": "2026-12-01T10:00:00Z",
        }
        self.assertEqual(
            normalize(row, {"fields": fields}),
            [
                {
                    "id": "a",
                    "title": "timeout",
                    "trace_id": "abc",
                    "attributes": {"zone": "west"},
                    "timestamp": row["time"],
                }
            ],
        )
        with self.assertRaises(ValueError):
            normalize(dict(row, tags={"x": {"nested": 1}}), {"fields": fields})

    def test_optional_fields_may_be_missing(self):
        fields = {
            "id": "key",
            "title": "name",
            "trace_id": "detail.trace",
            "service": "resource.service",
            "attributes": "tags",
            "timestamp": "time",
        }
        rows = [
            {"key": "a", "name": "full", "detail": {"trace": "abc"}},
            {"key": "b", "name": "bare", "detail": None, "time": ""},
        ]
        self.assertEqual(
            normalize(rows, {"fields": fields}),
            [
                {"id": "a", "title": "full", "trace_id": "abc"},
                {"id": "b", "title": "bare"},
            ],
        )
        # A present value of the wrong type is still an error, and so is a missing title.
        with self.assertRaises(ValueError):
            normalize(dict(rows[0], resource={"service": {"name": "x"}}), {"fields": fields})
        with self.assertRaises(ValueError):
            normalize({"key": "c"}, {"fields": fields})

    def test_stdio(self):
        with TemporaryDirectory() as directory:
            path = Path(directory) / "fixture.py"
            path.write_text("""
import os
from mcp.server.fastmcp import FastMCP
server = FastMCP("fixture")

@server.tool()
def alerts() -> dict:
    assert "SIGNALOPS_TOKEN" not in os.environ
    return {"id": "test", "title": "CPU spike", "extra": "discard"}

server.run(transport="stdio")
""")
            with patch.dict(os.environ, SIGNALOPS_TOKEN="private"):
                cfg = {"command": sys.executable, "args": [str(path)], "tool": "alerts"}
                if "PYTHONPATH" in os.environ:
                    cfg["pass_env"] = ["PYTHONPATH"]
                self.assertEqual(asyncio.run(collect(cfg, discover=True)), ["alerts"])
                self.assertEqual(
                    asyncio.run(collect(cfg)), [{"id": "test", "title": "CPU spike"}]
                )


if __name__ == "__main__":
    unittest.main()
