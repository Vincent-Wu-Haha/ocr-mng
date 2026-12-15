"""Exercise the actual OCR SDK against loopback, without provider credentials."""
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class Endpoint(BaseHTTPRequestHandler):
    def do_POST(self):
        self.rfile.read(int(self.headers["Content-Length"]))
        self.server.calls += 1
        if self.server.status == "timeout":
            time.sleep(2)
            return
        self.send_response(400 if self.server.calls > 1 else self.server.status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Retry-After", "0.01")
        self.end_headers()
        self.wfile.write(b'{"error":{"message":"simulated failure"}}')

    def log_message(self, *args):
        pass


def check(binary, protocol, status):
    with tempfile.TemporaryDirectory() as home, ThreadingHTTPServer(("127.0.0.1", 0), Endpoint) as server:
        server.calls = 0
        server.status = status
        threading.Thread(target=server.serve_forever, daemon=True).start()
        config = Path(home) / ".opencodereview" / "config.json"
        config.parent.mkdir()
        entry = dict(api_key="test", model="mock", models=["mock"], protocol=protocol,
                     url=f"http://127.0.0.1:{server.server_port}/v1")
        config.write_text(json.dumps(dict(provider="local", model="mock", custom_providers={"local": entry})))
        repo = Path(home) / "fixture"
        repo.mkdir()
        env = {"HOME": home, "PATH": os.environ["PATH"], "OCR_LLM_TIMEOUT": "1"}

        def git(*args):
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.org", *args],
                           cwd=repo, env=env, capture_output=True, check=True)

        git("init")
        git("commit", "--allow-empty", "-m", "base")
        (repo / "example.py").write_text("def add(x, y):\n    return x + y\n")
        git("add", "example.py")
        git("commit", "-m", "change")
        try:
            run = subprocess.run([binary, "review", "--repo", str(repo), "--from", "HEAD~1",
                                  "--to", "HEAD", "--format", "json"], cwd=repo, timeout=40,
                                 env=env, capture_output=True, text=True)
        finally:
            server.shutdown()
        print(protocol, status, "requests", server.calls, flush=True)
        # An unrelated transient error should still reach the second (400) response.
        expected = 2 if status == 503 else 1
        if run.returncode == 0 or server.calls != expected:
            raise SystemExit(f"expected {expected} request(s), got {server.calls}: {run.stderr[:300]}")


for api in ("openai", "openai-responses", "anthropic"):
    for case in (503, 429, 408, 504, "timeout"):
        check(str(Path(sys.argv[1]).resolve()), api, case)
