"""Exercise the actual OCR SDK against loopback, without provider credentials."""
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class Endpoint(BaseHTTPRequestHandler):
    def handle(self):
        if self.server.status != "tls":
            return super().handle()
        # Accept the TLS ClientHello but withhold the ServerHello. The real Go
        # transport should close this socket after its handshake deadline.
        self.connection.settimeout(20)
        if self.connection.recv(1) == b"\x16":
            self.server.calls += 1
            while self.connection.recv(4096):
                pass

    def do_POST(self):
        self.rfile.read(int(self.headers["Content-Length"]))
        self.server.calls += 1
        if self.server.status == "timeout":
            time.sleep(2)
            return
        self.send_response(400 if self.server.calls > 1 else self.server.status)
        self.send_header("Content-Type", "application/json")
        if self.server.calls == 1:
            self.send_header("x-should-retry", "true")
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
        scheme = "https" if status == "tls" else "http"
        entry = dict(api_key="test", model="mock", models=["mock"], protocol=protocol,
                     url=f"{scheme}://127.0.0.1:{server.server_port}/v1")
        config.write_text(json.dumps(dict(provider="local", model="mock", custom_providers={"local": entry})))
        repo = Path(home) / "fixture"
        repo.mkdir()
        env = {"HOME": home, "PATH": os.environ["PATH"], "OCR_LLM_TIMEOUT": "45" if status == "tls" else "1"}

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
                                  "--to", "HEAD", "--format", "json"], cwd=repo, timeout=55,
                                 env=env, capture_output=True, text=True)
        finally:
            server.shutdown()
        print(protocol, status, "requests", server.calls, flush=True)
        # An unrelated transient error should still reach the second (400) response.
        expected = {"tls": 3, 503: 2}.get(status, 1)
        if status == "tls" and "TLS handshake timeout" not in run.stderr:
            raise SystemExit(f"expected TLS handshake timeout: {run.stderr[:500]}")
        if run.returncode == 0 or server.calls != expected:
            raise SystemExit(f"expected {expected} request(s), got {server.calls}: {run.stderr[:300]}")


def check_protocol(api):
    for case in ("tls", 503, 401, 402, 403, 429, 408, 504, "timeout"):
        check(str(Path(sys.argv[1]).resolve()), api, case)


with ThreadPoolExecutor(max_workers=3) as pool:
    list(pool.map(check_protocol, ("openai", "openai-responses", "anthropic")))
