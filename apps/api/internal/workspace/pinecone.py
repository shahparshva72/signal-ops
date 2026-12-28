# Dedicated Fly Sprite. Only the approved gateway and bounded title request enter here.
import base64
import json
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def rank(encoded):
    try:
        config = json.loads(base64.b64decode(encoded))
        request = urllib.request.Request(
            config["gateway"] + "/rerank", json.dumps(config["body"]).encode(),
            {"Content-Type": "application/json", "X-Pinecone-Api-Version": "2026-04"})
        client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        with client.open(request, timeout=6) as response:
            data = response.read(32769)
        print("RANK:" + base64.b64encode(data).decode() + ":END")
    except Exception:
        print("RANK_FAILED")
