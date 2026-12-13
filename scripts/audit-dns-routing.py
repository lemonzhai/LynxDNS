"""Check live DNS routing against two isolated, counted loopback upstreams."""

import argparse
from contextlib import ExitStack
import hashlib
import importlib.util
import json
from pathlib import Path
import secrets
import shutil
import socket
import socketserver
import struct
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("route_fixture", Path(__file__).with_name("audit-dns-filter-parity.py"))
dns = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = dns
spec.loader.exec_module(dns)

API = "/web/api/v1"
DOMESTIC, REMOTE = "192.0.2.1", "192.0.2.2"
BLOCK, REJECT = "ad_block", "NXDOMAIN"
UNKNOWN = "unmatched.routing-audit.example.net"
LOCAL = "domestic.example.net"
FOREIGN = "remote.example.net"
OVERLAP = "overlap.example.net"
HIDDEN = "hidden.domestic.example.net"
TYPED = "typed.domestic.example.net"


class CountQueries(dns.FixtureDNS):
    def handle(self):
        data, _ = self.request
        self.server.received.append(dns.read_name(data, 12)[0])
        super().handle()


def upstream(stack, ip):
    server = stack.enter_context(socketserver.UDPServer((dns.LOOPBACK, 0), CountQueries))
    server.received = []
    answer = {**dns.BASE_ANSWERS, dns.A: socket.inet_aton(ip),
              dns.AAAA: socket.inet_pton(socket.AF_INET6, "2001:db8::" + ip[-1])}
    server.default_replies = {kind: (1, dns.rr(dns.QUESTION_OWNER, kind, data)) for kind, data in answer.items()}
    target = dns.encode_name("tracker.policy.example.net")
    server.overrides = {(HIDDEN, dns.A): (
        2, dns.rr(dns.QUESTION_OWNER, dns.CNAME, target) + dns.rr(target, dns.A, answer[dns.A]),
    )}
    dns.run_server(stack, server)
    return server


def query(port, name, kind, tx, transport):
    packet = dns.HEADER.pack(tx, 256, 1, 0, 0, 0) + dns.encode_name(name) + struct.pack("!2H", kind, 1)
    if transport == "tcp":
        with socket.create_connection((dns.LOOPBACK, port), timeout=4) as sock:
            sock.sendall(struct.pack("!H", len(packet)) + packet)
            with sock.makefile("rb") as stream:
                size = struct.unpack("!H", stream.read(2))[0]
                reply = stream.read(size)
    else:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.settimeout(4)
            sock.connect((dns.LOOPBACK, port))
            sock.send(packet)
            reply = sock.recv(8192)
    ident, flags, nquestions, *_ = dns.HEADER.unpack_from(reply)
    host, pos = dns.read_name(reply, dns.HEADER.size)
    if (ident != tx or not flags & 0x8000 or flags & 0x0200 or nquestions != 1 or
            host != name or struct.unpack_from("!2H", reply, pos) != (kind, 1)):
        raise ValueError(f"invalid {transport} DNS reply to {name}/{kind}")
    sig = dns.wire_signature(reply)
    if sig["rcode"] == 3 and not sig["answer"]:
        return REJECT
    if sig["rcode"] == 0:
        if not sig["answer"] and flags & 0x0400:
            return BLOCK
        if len(sig["answer"]) == 1 and sig["answer"][0][1] == kind:
            return sig["answer"][0][-1]
    return sig


def audit(stack, binary, report, geosite, expect_unavailable=False):
    work = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="lynx-routing-")))
    peers = {ip: upstream(stack, ip) for ip in (DOMESTIC, REMOTE)}
    web, port, native = dns.choose_ports()
    (work / "geo").mkdir()
    site = work / "geo/geosite.dat"
    if geosite:
        shutil.copyfile(geosite, site)
        # Mirror the shipped profile. Some snapshots have github and gfw
        # but no aggregate geolocation-!cn category.
        groups = {"domestic": ["cn", "apple-cn", "google-cn"],
                  "remote": ["geolocation-!cn", "google", "github", "gfw"]}
    else:
        site.write_text(f"@lab-cn\n.{LOCAL}\n.{OVERLAP}\n@lab-remote\n.{FOREIGN}\n.{OVERLAP}\n", encoding="utf-8")
        groups = {"domestic": ["lab-cn"], "remote": ["lab-remote"]}
    report["geosite_sha256"] = hashlib.sha256(site.read_bytes()).hexdigest()
    (work / "filter-lists").mkdir()
    (work / "filter-lists/custom-rules.txt").write_text(
        f"||ads.{LOCAL}^\n||ads.{FOREIGN}^\n||tracker.policy.example.net^$dnstype=CNAME\n||{TYPED}^$dnstype=AAAA\n",
        encoding="utf-8",
    )
    cfg = work / "config.yaml"
    cfg.write_text(json.dumps({
        "server": {"enabled": True, "listen_addr": dns.LOOPBACK, "listen_port": port},
        "api": {"addr": dns.LOOPBACK, "port": native},
        "web": {"addr": dns.LOOPBACK, "port": web},
        "log": {"file": str(work / "runtime.log"), "query_level": "off"},
        "geo": {"auto_update": False, "data_dir": str(work / "geo")},
        "dns": {"default": "domestic", "bootstrap": [],
                "domestic": [f"udp://{dns.LOOPBACK}:{peers[DOMESTIC].server_address[1]}"],
                "remote": [f"udp://{dns.LOOPBACK}:{peers[REMOTE].server_address[1]}"]},
        "advanced": {"cache": {"enabled": True, "lazy": False, "size": 128},
                     "leak_protection": {"enabled": True, "mode": "loose"}},
        "routing": {"geosite": groups},
    }), encoding="utf-8")
    args = [str(binary.resolve()), "-config", str(cfg)]
    password = secrets.token_hex(20)
    subprocess.run([*args, "-console-set-password"], input=password + "\n", cwd=work,
                   capture_output=True, text=True, check=True, timeout=15)

    def start():
        log = stack.enter_context((work / "console.log").open("ab"))
        process = subprocess.Popen(args, cwd=work, stdout=log, stderr=log)

        def stop():
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)

        stack.callback(stop)
        http = dns.api_client(web)
        dns.poll_ready(lambda: http("/", expect_json=False), "routing service", process)
        http(API + "/login", "POST", {"username": "root", "password": password})
        return http, stop

    http, stop = start()
    report["version"] = http(API + "/version")["data"]["version"]
    available = set(http(API + "/routing/options")["data"].get("categories") or [])
    report["categories_loaded"] = len(available)
    report["available_groups"] = {key: sorted(set(tags) & available) for key, tags in groups.items()}
    if expect_unavailable:
        if available:
            raise AssertionError("the expected invalid GeoSite snapshot was loaded")
    elif not all(report["available_groups"].values()):
        raise ValueError(f"GeoSite did not load both groups: {report['available_groups']}")

    def check(name, want, via, transport="udp", kind=dns.A):
        before = {ip: len(peer.received) for ip, peer in peers.items()}
        if transport == "trace":
            info = http(API + "/dns/lookup", "POST", {"type": dns.TYPES[kind], "domain": name, "trace": True})["data"]
            got = REJECT if info["rcode"] == REJECT else BLOCK if info["action"] == BLOCK else (
                info["answers"][0]["data"] if info["answers"] else info["rcode"])
            if via and info["trace"]["upstream_group"] != ("domestic" if via == DOMESTIC else "remote"):
                raise AssertionError(f"wrong diagnostic upstream for {name}")
        else:
            got = query(port, name, kind, 20 + len(report["checks"]), transport)
        packets = {ip: peer.received[before[ip]:] for ip, peer in peers.items()}
        row = {"mode": mode, "name": name, "kind": dns.TYPES[kind], "transport": transport,
               "want": want, "got": got, "upstream_packets": [len(packets[DOMESTIC]), len(packets[REMOTE])]}
        report["checks"].append(row)
        if want != got or any(names != ([name] if via == ip else []) for ip, names in packets.items()):
            raise AssertionError(row)

    def switch(mode):
        http(API + "/config", "PATCH", {"advanced": {"leak_protection": {"enabled": True, "mode": mode}}})

    def exercise(name, want, via):
        check(name, want, via)
        check(name, want, None, "tcp")  # Cache hit or local decision.
        check(name, want, via, "trace")  # Independent, uncached diagnostic query.

    if expect_unavailable:
        for mode in ("loose", "standard", "strict"):
            switch(mode)
            exercise(UNKNOWN, DOMESTIC, DOMESTIC)
            exercise("github.com", DOMESTIC, DOMESTIC)
            exercise(f"ads.{LOCAL}", BLOCK, None)
        report["passed"] = True
        return

    for name, kind in [(f"pin-local.{FOREIGN}", "domestic"), (f"pin-remote.{LOCAL}", "remote"),
                       ("pin.overflow.example.net", "domestic"), (f"ads.{FOREIGN}", "domestic")]:
        http(API + "/rules", "POST", {"type": kind, "domain": name, "enabled": True})
    for mode in ("loose", "standard", "strict", "loose"):
        switch(mode)
        normal = {"loose": DOMESTIC, "standard": REMOTE, "strict": REJECT}[mode]
        names = {"www.baidu.com": DOMESTIC, "github.com": REMOTE} if geosite else {
            LOCAL: DOMESTIC, FOREIGN: REMOTE, OVERLAP: DOMESTIC if mode == "loose" else REMOTE,
            HIDDEN: BLOCK, TYPED: DOMESTIC,
        }
        names.update({UNKNOWN: normal, f"pin-local.{FOREIGN}": DOMESTIC, f"pin-remote.{LOCAL}": REMOTE,
                      "pin.overflow.example.net": DOMESTIC, "printer.lan": DOMESTIC,
                      f"ads.{LOCAL}": BLOCK, f"ads.{FOREIGN}": BLOCK})
        for name, want in names.items():
            via = DOMESTIC if name == HIDDEN else want if want in peers else None
            exercise(name, want, via)
        check(TYPED, BLOCK, None, kind=dns.AAAA)
        check(f"ads.{LOCAL}", BLOCK, None, kind=dns.HTTPS)
        remote_v6 = "github.com" if geosite else f"ipv6.{FOREIGN}"
        check(remote_v6, "2001:db8::2", REMOTE, kind=dns.AAAA)
        check(remote_v6, "2001:db8::2", None, "tcp", dns.AAAA)
        print(mode, len(report["checks"]), "checks passed so far", flush=True)

    switch("strict")
    stop()
    http, stop = start()
    mode = "restart strict"
    check(UNKNOWN, REJECT, None)
    check("github.com" if geosite else FOREIGN, REMOTE, REMOTE)
    check("www.baidu.com" if geosite else LOCAL, DOMESTIC, DOMESTIC)
    check(f"ads.{FOREIGN}", BLOCK, None)
    for profile in ("strict", "standard"):
        switch(profile)
        for missing in ("remote", "domestic"):
            mode = f"{profile} missing {missing} GeoSite"
            http(API + "/config", "PATCH", {"routing": {"geosite": {**groups, missing: ["missing-category"]}}})
            exercise(UNKNOWN, DOMESTIC, DOMESTIC)
    mode = "loose remote default"
    http(API + "/config", "PATCH", {"routing": {"geosite": groups}, "dns": {"default": "remote"},
                                   "advanced": {"leak_protection": {"enabled": True, "mode": "loose"}}})
    exercise(UNKNOWN, REMOTE, REMOTE)
    report["passed"] = True


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--lynxdns", type=Path, required=True)
    cli.add_argument("--geosite", type=Path, help="Local GeoSite snapshot to exercise the shipped routing profile")
    cli.add_argument("--expect-unavailable", action="store_true", help="Check fallback with a known invalid GeoSite snapshot")
    cli.add_argument("--report", type=Path, required=True)
    args = cli.parse_args()
    if args.expect_unavailable and not args.geosite:
        cli.error("--expect-unavailable requires a known invalid --geosite file")
    report = {"passed": False, "binary_sha256": hashlib.sha256(args.lynxdns.read_bytes()).hexdigest(), "checks": []}
    try:
        with ExitStack() as stack:
            audit(stack, args.lynxdns, report, args.geosite, args.expect_unavailable)
    finally:
        args.report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(len(report["checks"]), "checks passed")


if __name__ == "__main__":
    main()
