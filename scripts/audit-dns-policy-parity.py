"""Replay DNS policy and SafeSearch precedence fixtures over isolated loopback DNS.

Run with --lynxdns, --adguardhome and --report. No remote lists are used.
Raw responses retain TTL and flags. Verdicts compare rcode, answer types/data
and actual upstream queries, with zero-address and NODATA blocking equivalent.
"""
import argparse
from contextlib import ExitStack
from hashlib import sha256
import importlib.util
import json
from pathlib import Path
import socket
import socketserver
import struct
import sys
import tempfile

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("dns_fixtures", Path(__file__).with_name("audit-dns-filter-parity.py"))
d = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = d
spec.loader.exec_module(d)

SVCB = 64
TYPES = {**d.TYPES, SVCB: "SVCB"}
RELAY = ("mask.icloud.com", "mask-h2.icloud.com", "mask-canary.icloud.com")
ENGINES = ("google", "bing", "youtube", "duckduckgo", "ecosia", "pixabay", "yandex")
PROFILES = ("default", "services", "rewrites", "search", "no-v6", "refused", "custom-ip")
DOMAINS = (
    "use-application-dns.net", "neutral.audit.example", "ads.audit.example", "allow.ads.audit.example",
    "rewrite.audit.example", *RELAY, "www.icloud.com", "youtube.com", "except.youtube.com",
    "www.google.com", "google.com", "www.google.co.uk", "bing.com", "www.bing.com",
    "duckduckgo.com", "www.ecosia.org", "www.youtube.com", "yandex.ru", "pixabay.com",
)
RULES = (
    "||active.audit.example^", "||ads.audit.example^", "@@||allow.ads.audit.example^",
    "@@||except.youtube.com^", "@@||www.google.com^", "||www.bing.com^",
    "||rewrite.audit.example^$dnsrewrite=192.0.2.89",
)
CASES = [(domain, kind) for domain in DOMAINS for kind in d.TYPES] + [
    ("_dns.resolver.arpa", SVCB), ("hint.audit.example", d.HTTPS),
    ("alias.audit.example", d.A), ("alias.audit.example", d.HTTPS), ("alias.audit.example", SVCB),
]
PRIORITY = {
    "none": "", "block": "||{}^", "important": "||{}^$important", "except": "@@||{}^",
    "forced-allow": "@@||{}^$important", "refused": "||{}^$dnsrewrite=REFUSED",
    "ip": "||{}^$dnsrewrite=192.0.2.53",
}
SEARCH = ("www.google.com", "www.bing.com")
EXTRA_SEARCH = {
    "google.com": "forcesafesearch.google.com", "bing.com": "strict.bing.com",
    "youtube.com": "restrictmoderate.youtube.com",
}


class Upstream(d.FixtureDNS):
    def handle(self):
        self.server.calls.append(d.read_name(self.request[0], 12)[0])
        super().handle()


def setup_upstream(stack):
    srv = stack.enter_context(socketserver.UDPServer((d.LOOPBACK, 0), Upstream))
    srv.calls = []
    values = {**d.BASE_ANSWERS, SVCB: d.BASE_ANSWERS[d.HTTPS]}
    srv.default_replies = {k: (1, d.rr(d.QUESTION_OWNER, k, x)) for k, x in values.items()}
    hints = b"\x00\x01\x00" + struct.pack("!HH", 6, 16) + socket.inet_pton(socket.AF_INET6, "2001:db8::22")
    srv.overrides = {("hint.audit.example", d.HTTPS): (1, d.rr(d.QUESTION_OWNER, d.HTTPS, hints))}
    target = d.encode_name("ads.audit.example")
    for kind in (d.HTTPS, SVCB):
        srv.overrides["alias.audit.example", kind] = (1, d.rr(d.QUESTION_OWNER, kind, b"\x00\x00" + target))
    srv.overrides["alias.audit.example", d.A] = (
        2, d.rr(d.QUESTION_OWNER, d.CNAME, target) + d.rr(target, d.A, d.BASE_ANSWERS[d.A]),
    )
    d.run_server(stack, srv)
    return srv


def configure(c, folder, engine, mode):
    agh = engine == "adguard_home"
    if agh:
        protection = policy = c["filtering"]
    else:
        c["advanced"]["discovery"] = {"firefox_canary": True}
        policy = c["advanced"]["client_defaults"] = {}
        protection = c["advanced"]["protection"] = {}
    protection["blocking_mode"] = "default"
    if mode == "services":
        policy["blocked_services"] = {"ids": ["icloud_private_relay", "youtube"]}
    elif mode == "search":
        if agh:
            policy["safe_search"] = dict.fromkeys(("enabled", *ENGINES), True)
        else:
            policy["family"] = True
            c["advanced"]["family"] = {"safe_search": True, "engines": list(ENGINES)}
    elif mode == "rewrites":
        rules = [f"|{name}|$dnsrewrite=NXDOMAIN;;" for name in RELAY]
        if agh:
            c["user_rules"] = rules
        else:
            path = folder / "filter-lists" / "custom-rules.txt"
            path.parent.mkdir(exist_ok=True)
            path.write_text("\n".join(rules) + "\n", encoding="utf-8")
    elif mode == "no-v6":
        (c["dns"] if agh else protection)["aaaa_disabled"] = True
    elif mode == "refused":
        protection["blocking_mode"] = "refused"
    elif mode == "custom-ip":
        protection.update(blocking_mode="custom_ip", blocking_ipv4="192.0.2.100",
                          blocking_ipv6="2001:db8::100", blocked_response_ttl=23)


def probe(sock, upstream, name, kind, tx):
    before = len(upstream.calls)
    msg, err = d.exchange(sock, d.Probe("policy", name, kind, d.OK), tx)
    if err:
        raise RuntimeError(err)
    tid, flags, qd, *_ = d.HEADER.unpack_from(msg)
    owner, end = d.read_name(msg, d.HEADER.size)
    if (tid != tx or not flags & 32768 or flags & 512 or qd != 1 or
            owner != name or struct.unpack_from("!2H", msg, end) != (kind, 1)):
        raise ValueError(f"invalid response header or question for {name}/{kind}")
    sig = d.wire_signature(msg)
    return {"rcode": sig["rcode"], "aa": bool(flags & 1024), "upstream": upstream.calls[before:],
            "answers": [[rr[1], rr[3], rr[4]] for rr in sig["answer"]],
            "soa": sum(rr[1] == 6 for rr in sig["authority"])}


def replay(engine, binary, mode, rules, cases, upstream, source):
    with ExitStack() as stack:
        work = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="dns-policy-")))
        web, port, native = d.choose_ports()
        version, count, _, process = d.start_engine(
            stack, work, str(binary.resolve()), engine, web, port, native,
            f"{d.LOOPBACK}:{upstream.server_address[1]}", source, cacheless=True,
            configure=lambda c: configure(c, work, engine, mode),
        )
        if count != len(rules):
            raise ValueError(f"{engine} loaded {count} of {len(rules)} rules")
        sock = stack.enter_context(socket.socket(socket.AF_INET, socket.SOCK_DGRAM))
        sock.connect((d.LOOPBACK, port))
        d.poll_ready(lambda: not probe(sock, upstream, "active.audit.example", d.A, 1)["upstream"], mode, process)
        checks = {f"{name}/{TYPES[kind]}": probe(sock, upstream, name, kind, i)
                  for i, (name, kind) in enumerate(cases, 10)}
        return {"version": version, "checks": checks}


def verdict(result):
    records = [(kind, value) for kind, _, value in result["answers"]]
    if result["rcode"] == 0 and all(k in (1, 28) and v in ("0.0.0.0", "::") for k, v in records):
        records = []
    return result["rcode"], records, result["upstream"]


def compare(mode, key, reference, candidate):
    """Identify documented extra checks only when the exact expected answers occur."""
    name, kind = key.split("/")
    r, c = verdict(reference), verdict(candidate)
    if key == "_dns.resolver.arpa/SVCB" and c != (0, [], []):
        return "unexpected"
    if name == "alias.audit.example" and kind in ("HTTPS", "SVCB"):
        if c != (5 if mode == "refused" else 0, [], [name]):
            return "unexpected"
        record = (d.HTTPS if kind == "HTTPS" else SVCB, [0, "ads.audit.example", ""])
        if r == (0, [record], [name]):
            return "alias_target"
    if mode == "services" and name in RELAY:
        if c != (3, [], []):
            return "unexpected"
        if r == (0, [], []):
            return "relay_response"
    if mode == "search" and name in EXTRA_SEARCH:
        target = EXTRA_SEARCH[name]
        if not c[1] or c[1][0] != (d.CNAME, target) or c[2] != [target]:
            return "unexpected"
        if r[0] == c[0] == 0 and r[2] == [name] and c[1][1:] == r[1]:
            return "apex_search"
    return "equal" if r == c else "unexpected"


def compare_pair(binaries, mode, rules, cases, upstream):
    with ExitStack() as stack:
        listing = stack.enter_context(d.ThreadingHTTPServer((d.LOOPBACK, 0), d.FixtureHTTP))
        listing.data = ("\n".join(rules) + "\n").encode()
        d.run_server(stack, listing)
        url = f"http://{d.LOOPBACK}:{listing.server_port}/list.txt"
        engines = {key: replay(key, binary, mode, rules, cases, upstream, url) for key, binary in binaries.items()}
    a, b = (engines[key]["checks"] for key in ("adguard_home", "lynxdns"))
    if len(a) != len(cases) or a.keys() != b.keys():
        raise ValueError("missing or duplicate probes")
    for row in (a, b):
        ctrl = row.get("neutral.audit.example/A")
        if ctrl and (ctrl["upstream"] != ["neutral.audit.example"] or ctrl["answers"][0][-1] != d.NEUTRAL_IP):
            raise ValueError("control did not reach the fixture")
    return {"engines": engines, "verdicts": {name: compare(mode, name, a[name], b[name]) for name in a}}


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--lynxdns", type=Path, required=True)
    cli.add_argument("--adguardhome", type=Path, required=True)
    cli.add_argument("--report", type=Path, required=True)
    args = cli.parse_args()
    binaries = {"adguard_home": args.adguardhome, "lynxdns": args.lynxdns}
    result = {"binary_sha256": {k: sha256(p.read_bytes()).hexdigest() for k, p in binaries.items()},
              "profiles": {}, "priority": {}, "totals": {}}
    with ExitStack() as stack:
        upstream = setup_upstream(stack)
        for mode in PROFILES:
            result["profiles"][mode] = compare_pair(binaries, mode, RULES, CASES, upstream)
        cases = [(site, kind) for site in SEARCH for kind in d.TYPES]
        for name, pattern in PRIORITY.items():
            rules = [RULES[0]] + ([pattern.format(site) for site in SEARCH] if pattern else [])
            result["priority"][name] = compare_pair(binaries, "search", rules, cases, upstream)
    for section in ("profiles", "priority"):
        counts = {}
        for batch in result[section].values():
            for verdict_name in batch["verdicts"].values():
                counts[verdict_name] = counts.get(verdict_name, 0) + 1
        result["totals"][section] = counts
        print(section, sum(counts.values()), counts)
    result["exact_parity"] = all(set(t) == {"equal"} for t in result["totals"].values())
    result["no_unexpected_differences"] = all("unexpected" not in t for t in result["totals"].values())
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    return 0 if result["no_unexpected_differences"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
