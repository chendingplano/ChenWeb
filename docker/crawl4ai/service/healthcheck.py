"""Read readiness without creating a forbidden container loopback connection."""
import json
from pathlib import Path
import sys
import time


def ready(path=Path("/tmp/semos-crawl4ai-ready.json")):
    try:
        data = json.loads(path.read_text())
        return (0 <= time.time() - data["checked_at"] < 15 and data["status"] == "ok"
                and data["version"] == "0.9.6" and data["service"] == "semos-crawl4ai"
                and data["service_version"] == "1.2.0" and all(data["capabilities"].get(key) is True
                    for key in ("request_guard", "robots_guard", "download_budget", "no_loopback_dependency", "browser_network_denied", "native_documents", "unreachable_outcome")))
    except (OSError, ValueError, KeyError, TypeError):
        return False


if __name__ == "__main__":
    sys.exit(0 if ready() else 1)
