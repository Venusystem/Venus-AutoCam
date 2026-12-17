#!/usr/bin/env python3
"""Venus Guard soak-test sampler (stdlib only; Windows and Linux).

Every --interval seconds for --duration it records one CSV row with:

* cloud /healthz status and latency
* `venus-agent status` result (queue depth, max check lag, devices, heap) parsed
  from JSON or `key: value` / `key=value` lines
* agent process CPU %, resident memory, threads/handles (OS tools)
* host CPU % and memory %
* optionally the cloud's view of the agent (GET /v1/agents: reachable, last_seen
  age, queue_depth) using a read-only dashboard account

At the end (or on Ctrl+C) it writes <out>.summary.json and evaluates the pass
criteria from scripts/soak/README.md. This tool only *measures*; running it for
72 hours against a real 64+ camera site is the soak test itself.

Examples:
  python soak.py --cloud-url https://guard.example.com --agent-exe "C:\\Program Files\\VenusGuard\\venus-agent.exe" ^
                 --agent-config C:\\ProgramData\\VenusGuard\\agent.local.json --out soak-site1.csv
  VG_SOAK_PASSWORD=... python soak.py --cloud-url ... --login-email soak-viewer@example.com --agent-id agt_123 ...
  python soak.py --self-test
"""
from __future__ import annotations

import argparse
import csv
import http.cookiejar
import http.server
import json
import os
import platform
import re
import shutil
import signal
import ssl
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone

FIELDS = [
    "timestamp_utc", "elapsed_s",
    "healthz_ok", "healthz_status", "healthz_latency_ms",
    "agent_status_ok", "agent_status_ms", "agent_version", "agent_uptime_s",
    "agent_queue_depth", "agent_max_check_lag_s", "agent_devices", "agent_heap_bytes",
    "proc_pid", "proc_cpu_pct", "proc_rss_bytes", "proc_threads", "proc_handles",
    "host_cpu_pct", "host_mem_used_pct",
    "cloud_agent_reachable", "cloud_agent_last_seen_age_s", "cloud_agent_queue_depth",
    "errors",
]

IS_WINDOWS = platform.system() == "Windows"
STATUS_KEYS = {
    "queue_depth": "agent_queue_depth",
    "max_check_lag_seconds": "agent_max_check_lag_s",
    "check_lag_seconds": "agent_max_check_lag_s",
    "devices": "agent_devices",
    "heap_bytes": "agent_heap_bytes",
    "uptime_seconds": "agent_uptime_s",
    "version": "agent_version",
}


def parse_duration(s: str) -> float:
    m = re.fullmatch(r"\s*(\d+(?:\.\d+)?)\s*([smhd]?)\s*", s)
    if not m:
        raise argparse.ArgumentTypeError(f"bad duration {s!r} (e.g. 30s, 15m, 72h)")
    return float(m.group(1)) * {"": 1, "s": 1, "m": 60, "h": 3600, "d": 86400}[m.group(2)]


def utcnow() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_status(text: str) -> dict:
    """Extract known metrics from agent `status` output (JSON or key/value lines)."""
    out: dict = {}
    text = text.strip()
    data = None
    try:
        data = json.loads(text)
    except ValueError:
        # Status may print a JSON object after a banner line.
        i = text.find("{")
        if i >= 0:
            try:
                data = json.loads(text[i:])
            except ValueError:
                data = None
    if isinstance(data, dict):
        flat: dict = {}

        def walk(d, depth=0):
            for k, v in d.items():
                if isinstance(v, dict) and depth < 3:
                    walk(v, depth + 1)
                else:
                    flat.setdefault(str(k).lower(), v)
        walk(data)
        for k, col in STATUS_KEYS.items():
            if k in flat:
                v = flat[k]
                out[col] = len(v) if isinstance(v, list) else v
        return out
    for line in text.splitlines():
        m = re.match(r"\s*([A-Za-z_ ]+?)\s*[:=]\s*(.+?)\s*$", line)
        if not m:
            continue
        k = m.group(1).strip().lower().replace(" ", "_")
        if k in STATUS_KEYS:
            v = m.group(2)
            num = re.match(r"^-?\d+(\.\d+)?", v)
            out[STATUS_KEYS[k]] = num.group(0) if (num and k != "version") else v
    return out


class ProcSampler:
    """CPU% (of all cores) and RSS for a process by name, plus host CPU/memory."""

    def __init__(self, name: str, pid: int | None = None):
        self.name = name
        self.fixed_pid = pid
        self.prev_proc = None  # (pid, cpu_seconds, wall)
        self.prev_host = None  # (busy, total)
        self.ncpu = os.cpu_count() or 1

    # ---- Linux ----
    def _linux_find_pid(self):
        if self.fixed_pid:
            return self.fixed_pid
        for d in os.listdir("/proc"):
            if d.isdigit():
                try:
                    with open(f"/proc/{d}/comm") as f:
                        if f.read().strip() == self.name:
                            return int(d)
                except OSError:
                    pass
        return None

    def _linux(self) -> dict:
        r: dict = {}
        pid = self._linux_find_pid()
        tck = os.sysconf("SC_CLK_TCK")
        if pid:
            try:
                with open(f"/proc/{pid}/stat") as f:
                    parts = f.read().rsplit(")", 1)[1].split()
                cpu = (int(parts[11]) + int(parts[12])) / tck
                r["proc_threads"] = int(parts[17])
                with open(f"/proc/{pid}/status") as f:
                    for line in f:
                        if line.startswith("VmRSS:"):
                            r["proc_rss_bytes"] = int(line.split()[1]) * 1024
                r["proc_handles"] = len(os.listdir(f"/proc/{pid}/fd"))
                r["proc_pid"] = pid
                self._cpu_pct(r, pid, cpu)
            except (OSError, IndexError, ValueError) as e:
                r["_err"] = f"proc:{e}"
        with open("/proc/stat") as f:
            vals = [int(x) for x in f.readline().split()[1:]]
        idle = vals[3] + (vals[4] if len(vals) > 4 else 0)
        total = sum(vals)
        if self.prev_host:
            dt = total - self.prev_host[1]
            if dt > 0:
                r["host_cpu_pct"] = round(100.0 * (1 - (idle - self.prev_host[0]) / dt), 1)
        self.prev_host = (idle, total)
        mem = {}
        with open("/proc/meminfo") as f:
            for line in f:
                k, v = line.split(":", 1)
                mem[k] = int(v.split()[0])
        if mem.get("MemTotal"):
            r["host_mem_used_pct"] = round(100.0 * (1 - mem.get("MemAvailable", 0) / mem["MemTotal"]), 1)
        return r

    # ---- Windows ----
    def _windows(self) -> dict:
        r: dict = {}
        sel = f"-Id {self.fixed_pid}" if self.fixed_pid else f"-Name '{self.name}'"
        ps = (
            f"$p = Get-Process {sel} -ErrorAction SilentlyContinue | Select-Object -First 1; "
            "$os = Get-CimInstance Win32_OperatingSystem; "
            "$cpu = (Get-CimInstance Win32_Processor | Measure-Object -Property LoadPercentage -Average).Average; "
            "[pscustomobject]@{ pid = $p.Id; cpu = $p.CPU; ws = $p.WorkingSet64; "
            "threads = $p.Threads.Count; handles = $p.HandleCount; host_cpu = $cpu; "
            "mem_total = $os.TotalVisibleMemorySize; mem_free = $os.FreePhysicalMemory } | ConvertTo-Json -Compress"
        )
        exe = shutil.which("powershell") or shutil.which("pwsh") or "powershell"
        cp = subprocess.run([exe, "-NoProfile", "-NonInteractive", "-Command", ps],
                            capture_output=True, text=True, timeout=30)
        d = json.loads(cp.stdout or "{}")
        if d.get("pid"):
            r.update(proc_pid=d["pid"], proc_rss_bytes=d.get("ws"), proc_threads=d.get("threads"),
                     proc_handles=d.get("handles"))
            self._cpu_pct(r, d["pid"], float(d.get("cpu") or 0))
        if d.get("host_cpu") is not None:
            r["host_cpu_pct"] = round(float(d["host_cpu"]), 1)
        if d.get("mem_total"):
            r["host_mem_used_pct"] = round(100.0 * (1 - float(d["mem_free"]) / float(d["mem_total"])), 1)
        return r

    def _cpu_pct(self, r: dict, pid: int, cpu_seconds: float):
        now = time.monotonic()
        if self.prev_proc and self.prev_proc[0] == pid:
            dw = now - self.prev_proc[2]
            if dw > 0:
                r["proc_cpu_pct"] = round(100.0 * (cpu_seconds - self.prev_proc[1]) / dw / self.ncpu, 2)
        self.prev_proc = (pid, cpu_seconds, now)

    def sample(self) -> dict:
        try:
            return self._windows() if IS_WINDOWS else self._linux()
        except Exception as e:  # sampling must never stop the soak
            return {"_err": f"os:{type(e).__name__}:{e}"}


class Cloud:
    def __init__(self, base: str, email: str | None, password: str | None, agent_id: str | None,
                 cafile: str | None, timeout: float):
        self.base = base.rstrip("/")
        self.email, self.password, self.agent_id = email, password, agent_id
        self.timeout = timeout
        ctx = ssl.create_default_context(cafile=cafile) if cafile else ssl.create_default_context()
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPSHandler(context=ctx), urllib.request.HTTPCookieProcessor(self.jar))
        self.logged_in = False

    def healthz(self) -> dict:
        t = time.monotonic()
        try:
            with self.opener.open(self.base + "/healthz", timeout=self.timeout) as resp:
                resp.read(4096)
                st = resp.status
        except urllib.error.HTTPError as e:
            st = e.code
        except Exception as e:
            return {"healthz_ok": 0, "healthz_status": "", "_err": f"healthz:{type(e).__name__}"}
        return {"healthz_ok": int(200 <= st < 300), "healthz_status": st,
                "healthz_latency_ms": round((time.monotonic() - t) * 1000, 1)}

    def _login(self):
        body = json.dumps({"email": self.email, "password": self.password}).encode()
        req = urllib.request.Request(self.base + "/v1/auth/login", data=body, method="POST",
                                     headers={"Content-Type": "application/json", "X-Venus-CSRF": "1"})
        with self.opener.open(req, timeout=self.timeout) as resp:
            resp.read()
        self.logged_in = True

    def agent_view(self) -> dict:
        if not (self.email and self.password and self.agent_id):
            return {}
        try:
            if not self.logged_in:
                self._login()
            try:
                resp = self.opener.open(self.base + "/v1/agents", timeout=self.timeout)
            except urllib.error.HTTPError as e:
                if e.code != 401:
                    raise
                self._login()  # session expired
                resp = self.opener.open(self.base + "/v1/agents", timeout=self.timeout)
            with resp:
                items = json.loads(resp.read()).get("items", [])
        except Exception as e:
            self.logged_in = False
            return {"_err": f"cloud:{type(e).__name__}"}
        for a in items:
            if a.get("id") == self.agent_id:
                r = {"cloud_agent_reachable": int(bool(a.get("reachable"))),
                     "cloud_agent_queue_depth": a.get("queue_depth")}
                if a.get("last_seen"):
                    seen = datetime.fromisoformat(a["last_seen"].replace("Z", "+00:00"))
                    r["cloud_agent_last_seen_age_s"] = round((datetime.now(timezone.utc) - seen).total_seconds(), 1)
                return r
        return {"_err": "cloud:agent_not_found"}


def agent_status(cmd: list[str], timeout: float) -> dict:
    if not cmd:
        return {}
    t = time.monotonic()
    try:
        cp = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
    except Exception as e:
        return {"agent_status_ok": 0, "_err": f"status:{type(e).__name__}"}
    r = parse_status(cp.stdout)
    r["agent_status_ok"] = int(cp.returncode == 0)
    r["agent_status_ms"] = round((time.monotonic() - t) * 1000, 1)
    if cp.returncode != 0:
        r["_err"] = f"status:exit{cp.returncode}"
    return r


def num(v):
    try:
        return float(v)
    except (TypeError, ValueError):
        return None


def summarize(path: str, interval: float, criteria: dict) -> dict:
    with open(path, newline="") as f:
        rows = list(csv.DictReader(f))
    s: dict = {"csv": path, "samples": len(rows)}
    if not rows:
        return s
    s["first"], s["last"] = rows[0]["timestamp_utc"], rows[-1]["timestamp_utc"]
    s["hours"] = round((num(rows[-1]["elapsed_s"]) or 0) / 3600, 2)
    hz = [r for r in rows if r["healthz_ok"] != ""]
    s["healthz_availability_pct"] = round(100 * sum(int(r["healthz_ok"]) for r in hz) / len(hz), 3) if hz else None
    lat = sorted(v for v in (num(r["healthz_latency_ms"]) for r in rows) if v is not None)
    s["healthz_p95_ms"] = lat[int(0.95 * (len(lat) - 1))] if lat else None
    st = [r for r in rows if r["agent_status_ok"] != ""]
    s["agent_status_ok_pct"] = round(100 * sum(int(r["agent_status_ok"]) for r in st) / len(st), 3) if st else None
    for col in ("agent_queue_depth", "agent_max_check_lag_s", "proc_cpu_pct", "proc_rss_bytes",
                "proc_handles", "host_cpu_pct", "cloud_agent_last_seen_age_s"):
        vals = [v for v in (num(r[col]) for r in rows) if v is not None]
        if vals:
            s[f"{col}_max"] = max(vals)
            s[f"{col}_avg"] = round(sum(vals) / len(vals), 2)
    # Leak indicator: average RSS / handles in the last hour vs the first hour after warm-up.
    per_hour = max(1, int(3600 / interval))
    for col in ("proc_rss_bytes", "proc_handles"):
        vals = [v for v in (num(r[col]) for r in rows) if v is not None]
        if len(vals) >= 3 * per_hour:
            first = sum(vals[per_hour:2 * per_hour]) / per_hour
            last = sum(vals[-per_hour:]) / per_hour
            s[f"{col}_growth_pct"] = round(100 * (last - first) / first, 2) if first else None
    q = [v for v in (num(r["agent_queue_depth"]) for r in rows) if v is not None]
    s["queue_drained_at_end"] = (q[-1] == 0) if q else None

    verdict = {}

    def check(name, value, ok):
        verdict[name] = "NO DATA" if value is None else ("PASS" if ok(value) else "FAIL")
    check("duration_hours>=%s" % criteria["hours"], s.get("hours"), lambda v: v >= criteria["hours"])
    check("healthz_availability>=%s%%" % criteria["availability"], s.get("healthz_availability_pct"),
          lambda v: v >= criteria["availability"])
    check("max_check_lag_s<=%s" % criteria["max_lag"], s.get("agent_max_check_lag_s_max"),
          lambda v: v <= criteria["max_lag"])
    check("rss_growth_pct<=%s" % criteria["rss_growth"], s.get("proc_rss_bytes_growth_pct"),
          lambda v: v <= criteria["rss_growth"])
    check("handle_growth_pct<=%s" % criteria["rss_growth"], s.get("proc_handles_growth_pct"),
          lambda v: v <= criteria["rss_growth"])
    check("proc_cpu_avg_pct<=%s" % criteria["cpu_avg"], s.get("proc_cpu_pct_avg"),
          lambda v: v <= criteria["cpu_avg"])
    check("queue_drained_at_end", s.get("queue_drained_at_end"), lambda v: v is True)
    s["criteria"] = verdict
    s["overall"] = "PASS" if verdict and all(v == "PASS" for v in verdict.values()) else "NOT MET"
    return s


def run(args) -> int:
    status_cmd: list[str] = []
    if args.status_cmd:
        status_cmd = json.loads(args.status_cmd) if args.status_cmd.startswith("[") else args.status_cmd.split()
    elif args.agent_exe:
        status_cmd = [args.agent_exe, "status"] + (["-config", args.agent_config] if args.agent_config else [])
    password = os.environ.get(args.password_env) if args.login_email else None
    cloud = Cloud(args.cloud_url, args.login_email, password, args.agent_id, args.cafile, args.timeout) \
        if args.cloud_url else None
    procs = ProcSampler(args.process_name, args.pid)

    new_file = not os.path.exists(args.out) or os.path.getsize(args.out) == 0
    stop = threading.Event()
    signal.signal(signal.SIGINT, lambda *_: stop.set())
    if hasattr(signal, "SIGTERM"):
        signal.signal(signal.SIGTERM, lambda *_: stop.set())

    start = time.monotonic()
    procs.sample()  # prime CPU deltas
    n = 0
    with open(args.out, "a", newline="") as f:
        w = csv.DictWriter(f, fieldnames=FIELDS, extrasaction="ignore")
        if new_file:
            w.writeheader()
        while not stop.is_set():
            tick = time.monotonic()
            row: dict = {"timestamp_utc": utcnow(), "elapsed_s": round(tick - start, 1)}
            errs = []
            parts = [cloud.healthz() if cloud else {}, agent_status(status_cmd, args.timeout),
                     procs.sample(), cloud.agent_view() if cloud else {}]
            for p in parts:
                if "_err" in p:
                    errs.append(p.pop("_err"))
                row.update(p)
            row["errors"] = ";".join(errs)
            w.writerow(row)
            f.flush()
            n += 1
            if not args.quiet:
                print(f"{row['timestamp_utc']} healthz={row.get('healthz_ok', '')} "
                      f"queue={row.get('agent_queue_depth', '')} lag={row.get('agent_max_check_lag_s', '')} "
                      f"cpu={row.get('proc_cpu_pct', '')} rss={row.get('proc_rss_bytes', '')} {row['errors']}",
                      flush=True)
            if (args.samples and n >= args.samples) or (time.monotonic() - start) >= args.duration:
                break
            stop.wait(max(0.0, args.interval - (time.monotonic() - tick)))

    summary = summarize(args.out, args.interval, {
        "hours": args.min_hours, "availability": args.min_availability, "max_lag": args.max_lag,
        "rss_growth": args.max_growth, "cpu_avg": args.max_cpu_avg})
    with open(args.out + ".summary.json", "w") as f:
        json.dump(summary, f, indent=2)
    print(json.dumps(summary, indent=2))
    return 0


def self_test() -> int:
    """Exercise the sampler against a local fake cloud and a fake status command."""
    import tempfile

    class H(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def _json(self, code, obj, headers=()):
            b = json.dumps(obj).encode()
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            for k, v in headers:
                self.send_header(k, v)
            self.send_header("Content-Length", str(len(b)))
            self.end_headers()
            self.wfile.write(b)

        def do_GET(self):
            if self.path == "/healthz":
                return self._json(200, {"ok": True})
            if self.path == "/v1/agents":
                if "vg_session=t" not in (self.headers.get("Cookie") or ""):
                    return self._json(401, {"error": "unauthorized"})
                return self._json(200, {"items": [{"id": "agt_1", "reachable": True, "queue_depth": 0,
                                                   "last_seen": utcnow()}]})
            self._json(404, {})

        def do_POST(self):
            n = int(self.headers.get("Content-Length") or 0)
            self.rfile.read(n)
            if self.path == "/v1/auth/login" and self.headers.get("X-Venus-CSRF") == "1":
                return self._json(200, {}, [("Set-Cookie", "vg_session=t; Path=/; HttpOnly")])
            self._json(403, {})

    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    url = f"http://127.0.0.1:{srv.server_address[1]}"
    fake_status = json.dumps([sys.executable, "-c",
                              "import json;print(json.dumps({'version':'1.0.0','uptime_seconds':5,"
                              "'queue_depth':0,'max_check_lag_seconds':1.5,'devices':65,'heap_bytes':1234}))"])
    assert parse_status("Queue depth: 7\nversion = 1.2.3\nmax_check_lag_seconds=2")["agent_queue_depth"] == "7"
    with tempfile.TemporaryDirectory() as d:
        out = os.path.join(d, "soak.csv")
        os.environ["VG_SOAK_SELFTEST_PW"] = "x"
        ns = build_parser().parse_args([
            "--cloud-url", url, "--status-cmd", fake_status, "--pid", str(os.getpid()),
            "--interval", "0.2", "--samples", "3", "--out", out, "--login-email", "a@b",
            "--password-env", "VG_SOAK_SELFTEST_PW", "--agent-id", "agt_1", "--quiet"])
        run(ns)
        with open(out, newline="") as f:
            rows = list(csv.DictReader(f))
        assert len(rows) == 3, rows
        r = rows[-1]
        assert r["healthz_ok"] == "1" and r["agent_status_ok"] == "1", r
        assert r["agent_queue_depth"] == "0" and r["agent_devices"] == "65", r
        assert r["cloud_agent_reachable"] == "1", r
        if not IS_WINDOWS:
            assert r["proc_rss_bytes"] and r["proc_cpu_pct"] != "", r
        assert os.path.exists(out + ".summary.json")
    srv.shutdown()
    print("SELF-TEST PASSED (harness only; this is not a soak result)")
    return 0


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--cloud-url", help="e.g. https://guard.example.com (polls /healthz)")
    p.add_argument("--agent-exe", help="path to venus-agent(.exe); runs `<exe> status`")
    p.add_argument("--agent-config", help="passed to status as -config")
    p.add_argument("--status-cmd", help="override status command (string, or JSON array)")
    p.add_argument("--process-name", default="venus-agent", help="process to measure (default venus-agent)")
    p.add_argument("--pid", type=int, help="measure this PID instead of looking up --process-name")
    p.add_argument("--login-email", help="read-only dashboard user for GET /v1/agents")
    p.add_argument("--password-env", default="VG_SOAK_PASSWORD", help="env var holding that user's password")
    p.add_argument("--agent-id", help="agent ID to look up in /v1/agents")
    p.add_argument("--cafile", help="CA bundle for a private TLS CA")
    p.add_argument("--interval", type=parse_duration, default=30.0, help="sample interval (default 30s)")
    p.add_argument("--duration", type=parse_duration, default=72 * 3600.0, help="total duration (default 72h)")
    p.add_argument("--samples", type=int, default=0, help="stop after N samples (testing)")
    p.add_argument("--timeout", type=float, default=10.0, help="per-probe timeout seconds")
    p.add_argument("--out", default="soak.csv", help="CSV path (appended to if it exists)")
    p.add_argument("--quiet", action="store_true")
    p.add_argument("--min-hours", type=float, default=72.0)
    p.add_argument("--min-availability", type=float, default=99.9)
    p.add_argument("--max-lag", type=float, default=120.0, help="max acceptable check lag seconds")
    p.add_argument("--max-growth", type=float, default=10.0, help="max RSS/handle growth %% first->last hour")
    p.add_argument("--max-cpu-avg", type=float, default=10.0, help="max average agent CPU %% of all cores")
    p.add_argument("--self-test", action="store_true", help="run the built-in harness self-test and exit")
    return p


def main() -> int:
    args = build_parser().parse_args()
    if args.self_test:
        return self_test()
    if not (args.cloud_url or args.agent_exe or args.status_cmd):
        print("nothing to measure: give --cloud-url and/or --agent-exe", file=sys.stderr)
        return 2
    return run(args)


if __name__ == "__main__":
    sys.exit(main())
