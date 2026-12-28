# Runs in a dedicated Sprite. Only the public query and Fly gateway URL enter it.
import base64
import json
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def search(encoded):
    try:
        config = json.loads(base64.b64decode(encoded))
        body = json.dumps({"query": config["query"], "numResults": 3,
                           "contents": {"text": {"maxCharacters": 500}}}).encode()
        req = urllib.request.Request(config["gateway"] + "/search", body,
                                     {"Content-Type": "application/json"})
        client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        with client.open(req, timeout=10) as response:
            rows = json.loads(response.read(262144))["results"]
        data = [{k: row.get(k) for k in ("title", "url", "text")} for row in rows[:3]]
        print("EXA:" + base64.b64encode(json.dumps(data).encode()).decode() + ":END")
    except Exception:
        print("EXA_FAILED")
