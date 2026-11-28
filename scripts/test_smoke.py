"""Reject a stale API response when the smoke port is already occupied."""

from http.server import BaseHTTPRequestHandler, HTTPServer
from threading import Thread
import os
import subprocess


class OldAPI(BaseHTTPRequestHandler):
    def do_GET(self):
        body = b'{"status":"live"}' if self.path.endswith("/live") else b'{"status":"ready"}'
        self.send_response(200)
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


def test_AC3_smoke_rejects_stale_API_response():
    server = HTTPServer(("127.0.0.1", 0), OldAPI)
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        environment = dict(os.environ, SMOKE_PORT=str(server.server_port))
        result = subprocess.run(
            ["bash", "scripts/smoke.sh"],
            env=environment,
            capture_output=True,
            text=True,
            timeout=15,
            check=False,
        )
        if result.returncode == 0 or "API process exited before becoming live" not in result.stderr:
            raise SystemExit("smoke accepted a stale API response or failed unexpectedly")
        print("occupied-port smoke regression: OK")
    finally:
        server.shutdown()
        server.server_close()


if __name__ == "__main__":
    test_AC3_smoke_rejects_stale_API_response()
