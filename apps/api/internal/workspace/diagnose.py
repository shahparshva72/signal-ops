# Executed only on disposable Sprites. No checkout, connector credentials or tools.
import base64
import json
import os
import subprocess


def diagnose(encoded):
    request = json.loads(base64.b64decode(encoded))
    result = subprocess.run(
        ["claude", "-p", "--model", request["model"], "--tools", "",
         "--no-session-persistence", "--output-format", "text"],
        input=request["prompt"], text=True, capture_output=True, check=True,
        env=dict(os.environ, CLAUDE_CODE_OAUTH_TOKEN=request["token"]),
        timeout=request["timeout"], cwd="/tmp")
    report = result.stdout.strip().removeprefix("```json").removesuffix("```").strip()
    print("DIAGNOSIS:" + base64.b64encode(report.encode()).decode() + ":END")
