"""Exercise offline upgrades and client filtering with real lists on loopback only."""
import argparse
from contextlib import contextmanager, ExitStack
from hashlib import sha256
import importlib.util
import json
from pathlib import Path
import secrets
import shutil
import socket
import socketserver
import subprocess
import sys
import tempfile
import time

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("protection_fixture", Path(__file__).with_name("audit-dns-filter-parity.py"))
d = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = d
spec.loader.exec_module(d)

API = "/web/api/v1"
CUSTOM = "||custom-one.example^\n||custom-two.example^\n||custom-three.example^\n"
A, B = "192.0.2.42", "192.0.2.43"


class ListServer(d.FixtureHTTP):
    def do_GET(self):
        self.server.requests += 1
        if self.server.offline:
            self.send_error(503)
            return
        super().do_GET()


def serve_file(lab, path):
    service = lab.enter_context(d.ThreadingHTTPServer((d.LOOPBACK, 0), ListServer))
    service.data = path.read_bytes()
    service.offline = False
    service.requests = 0
    d.run_server(lab, service)
    return service


def list_url(server):
    return f"http://{d.LOOPBACK}:{server.server_port}/list.txt"


def distinct_name(server, others):
    # Limit the test to simple, unambiguous DNS suffixes. The upstream is
    # synthetic and the report never contains a live feed's sample hostnames.
    candidates = []
    for text in server.data.decode("utf-8-sig").splitlines():
        if text.startswith("||") and text.endswith("^") and "." in text and "*" not in text and "$" not in text:
            name = text[2:-1]
            if not d.address(name) and name.isascii():
                candidates.append(name)
        if len(candidates) == 256:
            break
    for name in candidates:
        if not any(("||" + name + "^").encode() in other.data for other in others):
            return name
    raise ValueError("need a domain unique to this list")


def check(value, message):
    if not value:
        raise AssertionError(message)


def audit(lab, args, report):
    home = Path(lab.enter_context(tempfile.TemporaryDirectory(prefix="lynx-filter-audit-")))
    upstream = lab.enter_context(socketserver.UDPServer((d.LOOPBACK, 0), d.FixtureDNS))
    upstream.overrides = {}
    upstream.default_replies = {k: (1, d.rr(d.QUESTION_OWNER, k, x)) for k, x in d.BASE_ANSWERS.items()}
    d.run_server(lab, upstream)
    lists = {kind: serve_file(lab, getattr(args, kind)) for kind in ["block", "threat", "adult"]}
    report["lists"] = {kind: sha256(srv.data).hexdigest() for kind, srv in lists.items()}
    domains = {kind: distinct_name(srv, [other for other in lists.values() if other != srv]) for kind, srv in lists.items()}
    for kind in ("threat", "adult"):
        target = d.encode_name(domains[kind])
        upstream.overrides[f"{kind}.alias.example", 1] = (
            2, d.rr(d.QUESTION_OWNER, d.CNAME, target) + d.rr(target, 1, d.BASE_ANSWERS[1]))
    web, port, native = d.choose_ports()
    password = secrets.token_hex(20)
    first = home / "old"
    first.mkdir()
    config = first / "config.yaml"
    config.write_text(json.dumps({
        "server": {"enabled": True, "listen_addr": d.LOOPBACK, "listen_port": port},
        "api": {"addr": d.LOOPBACK, "port": native},
        "web": {"addr": d.LOOPBACK, "port": web},
        "dns": {"domestic": [f"udp://{d.LOOPBACK}:{upstream.server_address[1]}"], "remote": [], "bootstrap": []},
        "geo": {"auto_update": False, "data_dir": str(home / "empty-geo"), "ad_filter_update_hours": 0},
        "log": {"file": str(home / "service.log"), "query_level": "off"},
    }), encoding="utf-8")
    subprocess.run([args.previous.resolve(), "-config", config, "-console-set-password"], input=password + "\n",
                   capture_output=True, text=True, cwd=first, check=True, timeout=15)

    @contextmanager
    def engine(binary, work):
        with (home / "process.log").open("ab") as log:
            proc = subprocess.Popen([binary.resolve(), "-config", work / "config.yaml"], cwd=work, stdout=log, stderr=log)
            try:
                http = d.api_client(web)
                d.poll_ready(lambda: http("/", expect_json=False), "DNS console", proc)
                http(API + "/login", "POST", {"username": "root", "password": password})
                yield http, proc
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=8)

    def add(kind):
        src = http(API + "/geo/filter-lists", "POST", {"name": kind, "kind": kind, "enabled": True,
                                                          "url": list_url(lists[kind])})["data"]

        def ready():
            row = next(x for x in http(API + "/geo/filter-lists")["data"]["sources"] if x["id"] == src["id"])
            if row.get("error"):
                raise ValueError(f"{kind}: {row['error']}")
            return row["active"] and not row["updating"]

        d.poll_ready(ready, kind, proc)
        lists[kind].offline = True

    def baseline(tag):
        state = http(API + "/geo/filter-lists")["data"]
        check(all(x["enabled"] and x["active"] for x in state["sources"]), (tag, "missing source"))
        check(http(API + "/geo/filter-rules")["data"]["text"] == CUSTOM, (tag, "changed custom rules"))
        row = {"version": http(API + "/version")["data"]["version"],
               "lists": {s["kind"]: s["rule_count"] for s in state["sources"]}, "checks": 0}
        report["phases"][tag] = row
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.connect((d.LOOPBACK, port))
            for n, name in enumerate([domains["block"], "control.audit.example", "custom-one.example",
                                      "custom-two.example", "custom-three.example"]):
                want = d.OK if n == 1 else d.BLOCK
                for kind in d.TYPES:
                    verdict, error = d.ask(sock, d.Probe("baseline", name, kind, want), n * 100 + kind)
                    check(verdict == want, (tag, n, kind, error))
                    row["checks"] += 1
        print(tag, row, flush=True)
        return row

    def lookup(domain, ip, kind):
        return http(API + "/dns/lookup", "POST", {
            "domain": domain, "type": kind, "trace": True, "client_ip": ip,
        })["data"]

    def verify_profiles(row):
        for name in ["threat", "adult"]:
            for ip in [A, B]:
                for domain in [domains[name], f"{name}.alias.example"]:
                    info = lookup(domain, ip, "A")
                    hit = "filter" if domain == domains[name] else "response_filter"
                    if ip == A:
                        check(info["action"] == "ad_block" and info["trace"][hit]["source"] == name,
                              (name, hit, info["action"]))
                    else:
                        check(info["action"] != "ad_block" and info["answers"], (name, hit, "affected other peer"))
                    row["checks"] += 1
        for host in ("mask.icloud.com", "mask-canary.icloud.com", "mask-h2.icloud.com", "youtube.com"):
            for typ in ("A", "AAAA", "HTTPS"):
                for ip in (A, B):
                    info = lookup(host, ip, typ)
                    want = "NOERROR" if ip == B else ("REFUSED" if host == "youtube.com" else "NXDOMAIN")
                    check(info["rcode"] == want, (host, ip, typ, info["rcode"]))
                    row["checks"] += 1
        if args.registry:
            check(http(API + "/protection/status")["data"]["extended_services"], "registry unavailable")

    with engine(args.previous, first) as (http, proc):
        add("block")
        http(API + "/geo/filter-rules", "PUT", {"text": CUSTOM})
        original = baseline("before")
    # The run installer preserves this exact old profile as its rollback point.
    current = home / "upgraded"
    shutil.copytree(first, current)
    if args.registry:
        shutil.copyfile(args.registry, current / "service-registry.json")
    with engine(args.lynxdns, current) as (http, proc):
        check(baseline("offline-upgrade")["lists"] == original["lists"], "lost rules")
        check(lists["block"].requests == 1, "unexpected refresh")
        for kind in ("threat", "adult"):
            add(kind)
        policy = {"safe_browsing": True, "parental": True,
                  "blocked_services": {"ids": ["icloud_private_relay", "youtube"]}}
        http(API + "/config", "PATCH", {"advanced": {
            "client_groups": [{"name": "Lab", "policy": policy}],
            "filter_clients": [{"name": "Testing", "addresses": [A], "group": "Lab"}],
            "discovery": {"extended_services": bool(args.registry)}, "protection": {"blocking_mode": "refused"},
        }})
        verify_profiles(report["phases"]["offline-upgrade"])
        http(API + "/geo/filter-lists/refresh", "POST", {"kind": "threat"})

        def failed_refresh():
            sources = http(API + "/geo/filter-lists")["data"]["sources"]
            return any(s["kind"] == "threat" and not s["updating"] and s.get("error") and s["active"] for s in sources)

        d.poll_ready(failed_refresh, "retain previous threat list", proc)
        verify_profiles(report["phases"]["offline-upgrade"])
        http(API + "/config", "PATCH", {"advanced": {"protection": {"blocking_mode": "empty"}}})
    with engine(args.lynxdns, current) as (http, proc):
        restarted = baseline("offline-restart")
        check(len(restarted["lists"]) == 3, "lost classification feeds after restart")
        http(API + "/config", "PATCH", {"advanced": {"protection": {"blocking_mode": "refused"}}})
        verify_profiles(restarted)
    with engine(args.previous, first) as (http, proc):
        check(baseline("rollback")["lists"] == original["lists"], "rollback count")
    report["source_requests"] = {k: v.requests for k, v in lists.items()}
    report["passed"] = True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for key in ("lynxdns", "previous", "block", "threat", "adult", "registry", "report"):
        parser.add_argument("--" + key, type=Path, required=key != "registry")
    args = parser.parse_args()
    report = {"passed": False, "phases": {}, "binary_sha256": sha256(args.lynxdns.read_bytes()).hexdigest(),
              "previous_sha256": sha256(args.previous.read_bytes()).hexdigest()}
    try:
        with ExitStack() as lab:
            audit(lab, args, report)
    finally:
        args.report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
