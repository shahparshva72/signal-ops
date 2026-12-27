# Executed only on disposable Sprites. No checkout, connector credentials or tools.
import base64
import json
import os
import subprocess


def classify(output):
    # Report a fixed code only. Claude's own message may quote account details.
    text = output.lower()
    if "authenticate" in text or "401" in text or "/login" in text or "invalid api key" in text:
        return "claude_auth"
    if "usage limit" in text or "rate limit" in text or "429" in text or "limit reached" in text:
        return "claude_limit"
    return "claude_failed"


def diagnose(encoded):
    request = json.loads(base64.b64decode(encoded))
    try:
        result = subprocess.run(
            ["claude", "-p", "--model", request["model"], "--tools", "",
             "--no-session-persistence", "--output-format", "text"],
            input=request["prompt"], text=True, capture_output=True,
            env=dict(os.environ, CLAUDE_CODE_OAUTH_TOKEN=request["token"]),
            timeout=request["timeout"], cwd="/tmp")
    except FileNotFoundError:
        print("DIAGNOSIS_FAILED:claude_unavailable:END")
        return
    except subprocess.TimeoutExpired:
        print("DIAGNOSIS_FAILED:timeout:END")
        return
    if result.returncode != 0:
        print("DIAGNOSIS_FAILED:" + classify(result.stdout + result.stderr) + ":END")
        return
    print("DIAGNOSIS:" + base64.b64encode(result.stdout.strip().encode()).decode() + ":END")
