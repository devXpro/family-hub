"""The module's side of the request channel in Python (docs/CONTRACT.md, "Module requests").

A module that declares requests: true never calls the hub. The hub keeps a long poll open to the module's
GET /hub/v1/requests?wait_s=<s> and posts each result to POST /hub/v1/requests/{id}/result, both with the hub's
identity of scope "requests" (check it with verify.py's Verifier.verify(..., scope="requests")). Requests below is a
queue in memory that answers both endpoints and gives the module do(op, args), which waits for the result. Wire it
into your framework:

    rq = Requests()

    # GET /hub/v1/requests, after verify(..., "requests"): 200, application/json
    body = rq.poll(int(query.get("wait_s", "0")))           # holds the request at most wait_s (25) seconds

    # POST /hub/v1/requests/{id}/result, after verify(..., "requests"): always 204, also for an id you gave up on
    rq.result(path_id, json.loads(raw_body))

    # anywhere in the module (another thread than the poll's):
    status, error, result = rq.do("live.create", {"account": acc, "person": sub, "ttl_s": 900})

Self-test, no packages needed (stdlib only), against the vector next to this file:

    python3 requests.py requests-vector.json
"""

import json
import os
import re
import secrets
import sys
import threading
import time

MAX_WAIT, MAX_BATCH, MAX_ARGS, TIMEOUT, RESEND_AFTER = 25, 16, 64 << 10, 60, 15
REQUEST_ID = re.compile(r"^r-[0-9a-f]{16}$")


class Unavailable(Exception):
    """No result came in time: the hub did not poll, or its result was lost. The op may or may not have run."""


class Requests:
    def __init__(self, timeout=TIMEOUT, resend_after=RESEND_AFTER, now=time.monotonic):
        self._timeout, self._resend_after, self._now = timeout, resend_after, now
        self._cond = threading.Condition()
        self._pending = []  # oldest first: dicts {"req": {...}, "sent": time or None, "result": None}

    def do(self, op, args=None):
        """Asks the hub for op and waits for its result: (status, error, result). Raises Unavailable after the
        timeout. A refusal is a result too: check that status is 2xx."""
        req = {"id": "r-" + secrets.token_hex(8), "op": op}
        if args is not None:
            raw = json.dumps(args, separators=(",", ":"))
            if len(raw.encode()) > MAX_ARGS:
                raise ValueError("the args are longer than %d bytes" % MAX_ARGS)
            req["args"] = args
        p = {"req": req, "sent": None, "result": None}
        deadline = self._now() + self._timeout
        with self._cond:
            self._pending.append(p)
            self._cond.notify_all()
            while p["result"] is None:
                left = deadline - self._now()
                if left <= 0:
                    self._pending.remove(p)
                    raise Unavailable("no result in time")
                self._cond.wait(min(left, 1.0))
            r = p["result"]
        return r.get("status"), r.get("error", ""), r.get("result")

    def _due(self):
        now, out = self._now(), []
        for p in self._pending:
            if len(out) == MAX_BATCH:
                break
            if p["sent"] is None or now - p["sent"] >= self._resend_after:
                p["sent"] = now
                out.append(p["req"])
        return out

    def poll(self, wait_s):
        """The answer of GET /hub/v1/requests: what is due at once, else after at most wait_s seconds an empty list.
        A request handed out without a result is handed out again after resend_after seconds."""
        wait_s = max(0, min(int(wait_s), MAX_WAIT))
        deadline = self._now() + wait_s
        with self._cond:
            while True:
                due = self._due()
                left = deadline - self._now()
                if due or left <= 0:
                    return {"requests": due}
                self._cond.wait(min(left, 1.0))

    def result(self, request_id, body):
        """Takes the result of POST /hub/v1/requests/{id}/result; an id it does not know changes nothing."""
        with self._cond:
            for p in self._pending:
                if p["req"]["id"] == request_id:
                    p["result"] = body
                    self._pending.remove(p)
                    self._cond.notify_all()
                    return


def _selftest(path):
    with open(path, encoding="utf-8") as f:
        v = json.load(f)
    for good in v["ids"]["valid"]:
        assert REQUEST_ID.match(good), good
    for bad in v["ids"]["invalid"]:
        assert not REQUEST_ID.match(bad), bad

    clock = [1000.0]
    rq = Requests(timeout=5, resend_after=10, now=lambda: clock[0])
    assert rq.poll(0) == {"requests": []}

    done = {}
    t = threading.Thread(target=lambda: done.setdefault("r", rq.do(v["request"]["op"], v["request"]["args"])))
    t.start()
    while not rq._pending:
        time.sleep(0.01)
    got = rq.poll(0)["requests"]
    assert len(got) == 1 and REQUEST_ID.match(got[0]["id"]), got
    assert got[0]["op"] == v["request"]["op"] and got[0]["args"] == v["request"]["args"], got
    assert rq.poll(0) == {"requests": []}, "handed out once"
    clock[0] += 11
    assert rq.poll(0)["requests"][0]["id"] == got[0]["id"], "again after resend_after"
    rq.result("r-ffffffffffffffff", {"status": 204})  # unknown: nothing happens
    rq.result(got[0]["id"], v["created"])
    t.join(5)
    status, error, result = done["r"]
    assert status == 201 and error == "" and result == v["created"]["result"], done
    assert rq.poll(0) == {"requests": []}

    refused = {}
    t = threading.Thread(target=lambda: refused.setdefault("r", rq.do("nope.op")))
    t.start()
    while not rq._pending:
        time.sleep(0.01)
    req = rq.poll(0)["requests"][0]
    assert "args" not in req, req
    rq.result(req["id"], v["unknown_op"])
    t.join(5)
    assert refused["r"] == (400, "unknown_op", None), refused

    many = [threading.Thread(target=lambda: _quiet(rq.do, "live.delete", {"session": "l-0123456789abcdef"}))
            for _ in range(MAX_BATCH + 2)]
    for th in many:
        th.start()
    while len(rq._pending) < MAX_BATCH + 2:
        time.sleep(0.01)
    assert len(rq.poll(0)["requests"]) == MAX_BATCH
    assert len(rq.poll(0)["requests"]) == 2
    clock[0] += 6  # past the timeout: every do gives up
    for th in many:
        th.join(5)
    assert not rq._pending
    print("ok: the request channel behaves as the contract says")


def _quiet(fn, *args):
    try:
        fn(*args)
    except Unavailable:
        pass


if __name__ == "__main__":
    _selftest(sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(__file__), "requests-vector.json"))
