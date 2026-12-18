import base64
import json
import os
import re
import sys
from urllib.parse import urlsplit


token = os.environ.get("GRAFANA_LICENSE_TOKEN", "").strip()
if not token:
    sys.exit("Set GRAFANA_LICENSE_TOKEN to your Grafana Enterprise license.")

try:
    if not re.fullmatch(r"[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+){2}", token):
        raise ValueError
    _, payload, _ = (base64.urlsafe_b64decode(part + "=" * (-len(part) % 4)) for part in token.split("."))
    root_url = json.loads(payload)["sub"]
    if not isinstance(root_url, str) or re.search(r"[\x00-\x20\x7f-\x9f\ud800-\udfff]", root_url):
        raise ValueError
    url = urlsplit(root_url)
    if url.scheme not in ("http", "https") or not url.hostname or url.port == 0:
        raise ValueError
except (KeyError, TypeError, ValueError):
    sys.exit("GRAFANA_LICENSE_TOKEN must be a license JWT with an HTTP(S) root URL in its sub claim.")

os.environ["GRAFANA_LICENSE_TOKEN"] = token
os.environ["GF_SERVER_ROOT_URL"] = root_url
os.execvp(
    "docker",
    ["docker", "compose", "-f", "docker-compose.yaml", "-f", "docker-compose.enterprise.yaml", "up", "--build"],
)
