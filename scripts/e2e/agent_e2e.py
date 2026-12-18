#!/usr/bin/env python3
"""End-to-end driver for a real agent against a real cloud API (stdlib only).

Used by .github/workflows/windows-agent-e2e.yml on a Windows runner and runnable
locally against a development stack. It talks only to the cloud HTTP API, the
same way the dashboard does, and never sees camera credentials.

  provision  URL STATE           platform admin -> company -> admin password change
                                 -> site -> enrollment code (written to STATE)
  wait       URL STATE SECONDS EXPECT...
                                 poll /v1/devices until every EXPECT (device=health)
                                 holds, e.g. nvr-01=healthy cam-02=healthy
  incident   URL STATE SECONDS DEVICE CHECK STATE
                                 poll /v1/incidents until DEVICE/CHECK reaches STATE
  agent      URL STATE SECONDS reachable|unreachable
                                 poll /v1/agents until the enrolled agent matches

Platform admin credentials come from PLATFORM_ADMIN_EMAIL / PLATFORM_ADMIN_PASSWORD.
Exit status 0 = assertion met, 1 = not met before the deadline (details printed).
"""
import http.cookiejar
import json
import os
import secrets
import sys
import time
import urllib.error
import urllib.request


class Client:
    def __init__(self, base):
        self.base = base.rstrip("/")
        self.op = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(self, method, path, body=None, ok=(200,)):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(self.base + path, data=data, method=method)
        req.add_header("Content-Type", "application/json")
        req.add_header("X-Venus-CSRF", "1")
        try:
            with self.op.open(req, timeout=15) as r:
                code, raw = r.status, r.read()
        except urllib.error.HTTPError as e:
            code, raw = e.code, e.read()
        if code not in ok:
            raise SystemExit(f"{method} {path} -> HTTP {code}: {raw[:300]!r}")
        return json.loads(raw) if raw else {}

    def login(self, email, password):
        return self.call("POST", "/v1/auth/login", {"email": email, "password": password})


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


_session = {}


def company_client(url, st):
    """One sign-in per command; the cloud rate-limits repeated logins."""
    if url not in _session:
        c = Client(url)
        c.login(st["admin_email"], st["admin_password"])
        _session[url] = c
    return _session[url]


def provision(url, state_path):
    root = Client(url)
    root.login(os.environ["PLATFORM_ADMIN_EMAIL"], os.environ["PLATFORM_ADMIN_PASSWORD"])
    me = root.call("GET", "/v1/me")
    if me.get("must_change_password"):
        newpw = "root-" + secrets.token_hex(12)
        root.call("POST", "/v1/auth/password",
                  {"current_password": os.environ["PLATFORM_ADMIN_PASSWORD"], "new_password": newpw})
    cid = "e2e" + secrets.token_hex(3)
    email = f"admin@{cid}.test"
    out = root.call("POST", "/v1/admin/companies", {
        "id": cid, "name": f"E2E {cid}", "package_id": "professional",
        "admin_email": email, "admin_name": "E2E Admin"})
    temp = out["temporary_password"]
    c = Client(url)
    c.login(email, temp)
    password = "e2e-" + secrets.token_hex(12)
    c.call("POST", "/v1/auth/password", {"current_password": temp, "new_password": password})
    c = Client(url)
    c.login(email, password)
    c.call("POST", "/v1/sites", {"id": "site-1", "name": "Windows E2E site", "timezone": "UTC"})
    enr = c.call("POST", "/v1/agents/enrollment", {"site_id": "site-1", "name": "Windows runner"})
    st = {"company": cid, "admin_email": email, "admin_password": password,
          "agent_id": enr["agent_id"], "code": enr["code"]}
    with open(state_path, "w", encoding="utf-8") as f:
        json.dump(st, f)
    print(f"provisioned company {cid}, agent {enr['agent_id']} (code and passwords in state file)")


def poll(seconds, fn):
    deadline, last = time.time() + seconds, None
    while True:
        ok, last = fn()
        if ok:
            return last
        if time.time() > deadline:
            print("NOT MET before deadline. Last observation:")
            print(json.dumps(last, indent=1, default=str))
            sys.exit(1)
        time.sleep(5)


def wait_devices(url, st, seconds, expects):
    want = dict(e.split("=", 1) for e in expects)

    def check():
        items = company_client(url, st).call("GET", "/v1/devices")["items"]
        got = {d["device_id"]: d for d in items}
        ok = all(got.get(k, {}).get("health") == v for k, v in want.items())
        return ok, [{"device": d["device_id"], "health": d["health"],
                     "checks": [(c["check_id"], c["status"], c.get("detail")) for c in d["checks"]]}
                    for d in items]

    res = poll(seconds, check)
    for d in res:
        print(f"{d['device']}: {d['health']}")
        for c in d["checks"]:
            print(f"    {c[0]:<16} {c[1]:<14} {c[2]}")


def wait_incident(url, st, seconds, device, check_id, state):
    def check():
        items = company_client(url, st).call("GET", "/v1/incidents")["items"]
        hit = [i for i in items if i["device_id"] == device and i["check_id"] == check_id]
        return bool(hit) and hit[0]["state"] == state, hit[:3]

    res = poll(seconds, check)
    print(f"incident #{res[0]['id']} {device}/{check_id}: {state}")


def wait_agent(url, st, seconds, want):
    def check():
        items = company_client(url, st).call("GET", "/v1/agents")["items"]
        a = [x for x in items if x["id"] == st["agent_id"]]
        reachable = bool(a) and a[0].get("reachable") is True
        return reachable == (want == "reachable"), a

    res = poll(seconds, check)
    print(f"agent {st['agent_id']}: {want} (status {res[0].get('status')}, version {res[0].get('version')})")


def main(argv):
    if len(argv) < 3:
        raise SystemExit(__doc__)
    cmd, url, state = argv[0], argv[1], argv[2]
    if cmd == "provision":
        return provision(url, state)
    st, seconds, rest = load(state), int(argv[3]), argv[4:]
    if cmd == "wait":
        return wait_devices(url, st, seconds, rest)
    if cmd == "incident":
        return wait_incident(url, st, seconds, *rest)
    if cmd == "agent":
        return wait_agent(url, st, seconds, rest[0])
    raise SystemExit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
