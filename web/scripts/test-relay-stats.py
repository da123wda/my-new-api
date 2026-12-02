#!/usr/bin/env python3
"""真实测试 RelayStatsMiddleware：发一组请求，捕获 request_id 与最终状态码，
再核对 api_user_model_minute / api_error_status_minute 的写入是否符合口径。

场景：
  T1 真实渠道非流式成功      -> total+1, error+0
  T2 mock 首轮 500 重试成功   -> total+1, error+0（中间 500 不进统计）
  T3 401 鉴权失败             -> total+1(user=0), error+1, 明细 401
  T4 404 模型不存在           -> total+1, error+1, 明细 404
  T5 真实渠道流式成功         -> total+1, error+0

核对方式：
  - 失败明细按 request_id 精确匹配 api_error_status_minute
  - 汇总按 (分钟bucket, user, model) 对比测试前后增量
"""
import json
import subprocess
import time
import urllib.error
import urllib.request

BASE = "http://localhost:3000"
ROOT = {"username": "root", "password": "Test123456!"}
RELAY_KEY = "2OISVq01GBh58dsVwKmr9uncHzzqyoEA5bPnthh31tj63gHU"
REAL_MODEL = "deepseek-v4.1-flash"
MOCK_MODEL = "mock-retry-model"
BAD_MODEL = "definitely-not-exist-model-xyz"


def http(method, url, data=None, headers=None, timeout=90):
    body = json.dumps(data).encode() if data is not None else None
    h = {"Content-Type": "application/json"}
    if headers:
        h.update(headers)
    req = urllib.request.Request(url, data=body, headers=h, method=method)
    try:
        r = urllib.request.urlopen(req, timeout=timeout)
        return r.status, r.read().decode(), dict(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(), dict(e.headers)


def psql(sql):
    out = subprocess.run(
        ["docker", "compose", "exec", "-T", "postgres", "psql", "-U", "root",
         "-d", "new-api", "-t", "-A", "-F", "|", "-c", sql],
        cwd=r"C:\app\dev\new_api\new-api", capture_output=True, text=True,
    )
    return out.stdout.strip()


def snapshot():
    """返回 {(bucket,user,model): (total,error)}"""
    rows = psql("SELECT bucket_ts,user_id,model_name,total_count,error_count "
                "FROM api_user_model_minute;")
    snap = {}
    for line in rows.splitlines():
        if not line.strip():
            continue
        b, u, m, t, e = line.split("|")
        snap[(int(b), int(u), m)] = (int(t), int(e))
    return snap


def main():
    status, body, _ = http("POST", BASE + "/api/user/login", ROOT)
    access = json.loads(body)["data"]["access_token"]
    auth = {"Authorization": "Bearer " + access}

    print("=== BEFORE ===")
    before = snapshot()

    http("GET", "http://localhost:8899/reset")  # mock 计数器归零
    results = []

    def run(name, model, key=RELAY_KEY, stream=False):
        payload = {
            "model": model,
            "messages": [{"role": "user", "content": "relay stats middleware test"}],
            "stream": stream,
            "max_tokens": 30,
        }
        st, bd, hd = http("POST", BASE + "/v1/chat/completions", payload,
                          {"Authorization": "Bearer " + key})
        rid = hd.get("X-Oneapi-Request-Id", "")
        results.append((name, st, rid, model))
        print(f"  {name}: status={st} request_id={rid} stream={stream}")

    # T1 真实渠道非流式成功
    run("T1 real-success", REAL_MODEL)
    # T2 mock 首轮 500 + 重试 200
    run("T2 mock-retry-success", MOCK_MODEL)
    # T3 401 无效 key
    run("T3 invalid-key-401", REAL_MODEL, key="sk-invalid-for-relaystats-test")
    # T4 404 模型不存在
    run("T4 model-not-found-404", BAD_MODEL)
    # T5 真实渠道流式成功
    run("T5 real-stream-success", REAL_MODEL, stream=True)

    # 等待异步批量写入 flush
    time.sleep(3)

    print("\n=== AFTER (diff only) ===")
    after = snapshot()
    allkeys = set(before) | set(after)
    for k in sorted(allkeys, key=lambda x: (x[0], x[1], x[2])):
        b = before.get(k, (0, 0))
        a = after.get(k, (0, 0))
        if a != b:
            print(f"  bucket={k[0]} user={k[1]:<3} model={k[2] or '(empty)':<24} "
                  f"total {b[0]}->{a[0]} (+{a[0]-b[0]})  error {b[1]}->{a[1]} (+{a[1]-b[1]})")

    print("\n=== ERROR DETAIL (by request_id) ===")
    for name, st, rid, model in results:
        if not rid:
            print(f"  {name}: NO request_id")
            continue
        rows = psql(f"SELECT http_status,user_id,model_name FROM api_error_status_minute "
                    f"WHERE request_id='{rid}';")
        print(f"  {name} (expected http={st}): {rows or '(no detail row)'}")

    print("\n=== TRACE attempt_count (cross-check) ===")
    for name, st, rid, model in results:
        if not rid:
            continue
        rows = psql(f"SELECT status,http_status,attempt_count FROM request_traces "
                    f"WHERE request_id='{rid}';")
        print(f"  {name}: {rows or '(no trace)'}")


if __name__ == "__main__":
    main()
