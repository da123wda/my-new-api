#!/usr/bin/env python3
"""端到端模拟一次「上游首轮 500、重试后 200」的请求，产生链路追踪数据。

前置：
  1) python web/scripts/mock-retry-upstream.py  已在宿主机 8899 启动
  2) docker compose 的 new-api 可通过 host.docker.internal:8899 访问宿主机
  3) 系统选项 RetryTimes >= 1、SelfUseModeEnabled = true

流程：
  - 登录 root 拿 access_token
  - 通过 API 创建一个指向 mock 上游的临时渠道（专用模型 mock-retry-model）
  - 重置 mock 计数器
  - 用普通 API token 发 /v1/chat/completions，触发首轮失败 + 重试成功
  - 打印响应，供后续查询 request_traces / request_attempts / payloads
"""
import json
import urllib.error
import urllib.request

BASE = "http://localhost:3000"
ROOT_USER = "root"
ROOT_PASS = "Test123456!"
RELAY_KEY = "2OISVq01GBh58dsVwKmr9uncHzzqyoEA5bPnthh31tj63gHU"
MOCK_MODEL = "mock-retry-model"


def http(method, url, data=None, headers=None):
    body = json.dumps(data).encode() if data is not None else None
    h = {"Content-Type": "application/json"}
    if headers:
        h.update(headers)
    req = urllib.request.Request(url, data=body, headers=h, method=method)
    try:
        resp = urllib.request.urlopen(req)
        return resp.status, resp.read().decode(), dict(resp.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(), dict(e.headers)


def main():
    # 1. 登录
    status, body, _ = http("POST", BASE + "/api/user/login",
                           {"username": ROOT_USER, "password": ROOT_PASS})
    access = json.loads(body)["data"]["access_token"]
    auth = {"Authorization": "Bearer " + access}
    print("[1] login ok")

    # 2. 找到或创建 mock 渠道
    status, body, _ = http("GET", BASE + "/api/channel/", headers=auth)
    data = json.loads(body).get("data", [])
    channels = data if isinstance(data, list) else data.get("items", [])
    ch = next((c for c in channels if c.get("name") == "mock-retry-tmp"), None)
    if ch is None:
        channel = {
            "type": 59,
            "name": "mock-retry-tmp",
            "key": "sk-mock",
            "status": 1,
            "base_url": "http://host.docker.internal:8899",
            "models": MOCK_MODEL,
            "group": "default",
            "priority": 0,
            "weight": 0,
        }
        status, body, _ = http("POST", BASE + "/api/channel/",
                               {"mode": "single", "channel": channel}, auth)
        print("[2] create channel:", status, body[:200])
        ch = json.loads(body).get("data")
    else:
        print("[2] reuse existing mock channel id=", ch.get("id"))
    print("    channel id =", ch.get("id") if isinstance(ch, dict) else ch)

    # 3. 重置 mock 计数器
    status, body, _ = http("GET", "http://localhost:8899/reset")
    print("[3] mock reset:", status, body)

    # 4. 发起请求（首轮 500，重试 200）
    payload = {
        "model": MOCK_MODEL,
        "messages": [
            {"role": "system", "content": "retry trace verification"},
            {"role": "user", "content": "please trigger a retry and then succeed"},
        ],
        "stream": False,
        "max_tokens": 50,
    }
    status, body, hdrs = http(
        "POST", BASE + "/v1/chat/completions", payload,
        {"Authorization": "Bearer " + RELAY_KEY},
    )
    print("[4] relay status:", status)
    print("    X-Oneapi-Request-Id:", hdrs.get("X-Oneapi-Request-Id"))
    print("    body:", body[:600])
    print("\nDONE. 用 X-Oneapi-Request-Id 查询 request_traces / request_attempts / payloads。")


if __name__ == "__main__":
    main()
