#!/usr/bin/env python3
"""重试验证用的 mock 上游：首轮返回 500，后续返回 200。

用法：
    python3 web/scripts/mock-retry-upstream.py

配合 docker-compose 中的 new-api 使用（容器通过 host.docker.internal 访问）。
GET /reset 可把计数器归零，便于重复验证。
"""
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

counter = {"n": 0}
lock = threading.Lock()


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/reset":
            with lock:
                counter["n"] = 0
            self._send(200, b"ok", "text/plain")
            return
        self._send(200, b"mock", "text/plain")

    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0))
        self.rfile.read(length)
        with lock:
            counter["n"] += 1
            n = counter["n"]
        print(f"[mock] POST #{n} {self.path}", flush=True)

        if n == 1:
            payload = {
                "error": {
                    "message": "simulated upstream failure",
                    "type": "server_error",
                }
            }
            self._send(500, json.dumps(payload).encode(), "application/json")
            return

        payload = {
            "id": f"chatcmpl-mock-retry-{n}",
            "object": "chat.completion",
            "created": 1796200000,
            "model": "mock-model",
            "choices": [{
                "index": 0,
                "message": {
                    "role": "assistant",
                    "content": f"retry succeeded on attempt {n}",
                },
                "finish_reason": "stop",
            }],
            "usage": {
                "prompt_tokens": 10,
                "completion_tokens": 5,
                "total_tokens": 15,
            },
        }
        self._send(200, json.dumps(payload).encode(), "application/json")

    def _send(self, status, data, content_type):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("X-Request-Id", f"mock-upstream-{status}")
        self.send_header("X-Oneapi-Request-Id", f"mock-upstream-{status}")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, fmt, *args):
        pass


if __name__ == "__main__":
    print("mock retry upstream on 0.0.0.0:8899", flush=True)
    ThreadingHTTPServer(("0.0.0.0", 8899), Handler).serve_forever()
