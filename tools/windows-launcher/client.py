import json
from http.client import HTTPConnection

QUESTION = "请简单介绍分布式推理。"


def request(base, path, body=None):
    conn = HTTPConnection(base.removeprefix("http://"), timeout=120 if body else 2)
    try:
        if body:
            conn.request("POST", path, json.dumps(body), {"Content-Type": "application/json"})
        else:
            conn.request("GET", path)
        response = conn.getresponse()
        if path == "/health" and response.status == 503:
            return {"status": "loading"}
        if response.status != 200:
            raise ValueError
        return json.loads(response.read(1048576))
    finally:
        conn.close()


def status(base):
    instances = request(base, "/api/v1/monitor/status")["backend_instances"]
    return sum(item["available"] is True for item in instances), len(instances)


def answer(base, model):
    result = request(base, "/v1/chat/completions", {
        "model": model, "max_tokens": 512,
        "messages": [{"role": "user", "content": QUESTION}]
    })
    return result["choices"][0]["message"]["content"].strip()
