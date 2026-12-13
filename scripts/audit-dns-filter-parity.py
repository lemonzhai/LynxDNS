"""Compare a DNS list against isolated LynxDNS and reference processes.

The list, DNS upstream, and both consoles are served on loopback. A strict
reader inventories every anchored domain, IP rule, and exception in the input.
Any other rule syntax fails the audit so omissions cannot pass as matches.

The audit compares blocking decisions, accepting NXDOMAIN and empty NOERROR
as equivalent against the controlled upstream. It writes a report even when
the engines disagree and exits nonzero if there is a discrepancy. Optional
wire samples record RCODE, ordered records, and TTLs without the DNS caches.
"""

import argparse
import base64
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from dataclasses import dataclass
import gzip
import hashlib
import ipaddress
import json
from http.cookiejar import CookieJar
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import re
import secrets
import socket
import socketserver
import struct
import subprocess
import tempfile
import threading
import time
from urllib.request import HTTPCookieProcessor, ProxyHandler, Request, build_opener


LOOPBACK = "127.0.0.1"
TEST_ZONE = "filter-parity-audit.test"
NEUTRAL_IP = "192.0.2.42"
NEUTRAL_IPV6 = "2001:db8::42"
A, AAAA, HTTPS, CNAME = 1, 28, 65, 5
TYPES = {A: "A", AAAA: "AAAA", HTTPS: "HTTPS"}
DIRECT_STAGES = {stage: {kind: f"{stage}_{label.lower()}" for kind, label in TYPES.items()}
                 for stage in ("domain", "subdomain")}
BASE_ANSWERS = {
    A: socket.inet_aton(NEUTRAL_IP),
    AAAA: socket.inet_pton(socket.AF_INET6, NEUTRAL_IPV6),
    HTTPS: b"\x00\x01\x00\x00\x01\x00\x03\x02h2",  # 1 . alpn=h2
}
QUESTION_OWNER = b"\xc0\x0c"
OK, BLOCK, ERROR = 1, 2, 0
RULE = re.compile(r"(@@)?\|\|([^\s^]+)\^")
HOST = re.compile(r"[a-z0-9_.-]+")
HEADER = struct.Struct("!6H")
RR_HEADER = struct.Struct("!HHIH")


def address(value):
    try:
        parsed = ipaddress.ip_address(value)
    except ValueError:
        return None
    return getattr(parsed, "ipv4_mapped", None) or parsed


def inventory(data):
    blocked, allowed = {}, {}
    hosts, addresses = set(), set()
    version = None
    for number, raw in enumerate(data.decode("utf-8-sig").splitlines(), 1):
        line = raw.strip()
        if line.startswith("! Version:"):
            version = line.partition(":")[2].strip()
        if not line or line.startswith(("!", "#", "[")):
            continue
        match = RULE.fullmatch(line)
        if not match:
            raise ValueError(f"Unsupported rule at line {number}")
        exception = bool(match[1])
        original = match[2].removesuffix(".").lower()
        ip = address(original)
        if ip is not None and "%" not in original:
            key = str(ip)
            addresses.add(ip)
            flag = exception
        else:
            key = original
            if not HOST.fullmatch(key) or "." not in key or len(key) > 253 or any(
                not 1 <= len(label) <= 63 for label in key.split(".")
            ):
                raise ValueError(f"Invalid DNS name or address at line {number}")
            hosts.add(key)
            flag = True
        rules = allowed if exception else blocked
        if key in rules:
            raise ValueError(f"Duplicate normalized rule at line {number}")
        rules[key] = flag
    if not blocked:
        raise ValueError("The input has no blocking rules")
    return {"block": blocked, "allow": allowed}, sorted(hosts), sorted(addresses, key=str), version


def suffix_match(name, rules):
    candidate = name
    while candidate:
        if candidate in rules:
            return True
        candidate = candidate.partition(".")[2]
    return False


def blocked_name(name, rules):
    return suffix_match(name, rules["block"]) and not suffix_match(name, rules["allow"])


def encode_name(name):
    return b"".join(bytes([len(label)]) + label.encode("ascii") for label in name.split(".")) + b"\0"


def read_name(data, pos):
    labels, end = [], None
    for _ in range(128):
        length = data[pos]
        pos += 1
        if length == 0:
            return ".".join(labels), pos if end is None else end
        if length & 192 == 192:
            if end is None:
                end = pos + 1
            pos = ((length & 63) << 8) + data[pos]
        else:
            labels.append(data[pos : pos + length].decode("ascii"))
            pos += length
    raise ValueError("Invalid DNS name")


def rr(owner, kind, payload):
    return owner + RR_HEADER.pack(kind, 1, 60, len(payload)) + payload


@dataclass(frozen=True, slots=True)
class Probe:
    stage: str
    name: str
    kind: int
    expected: int
    target: str | None = None


def make_probes(rules, hosts, addresses, witness=None):
    probes, overrides = [], {}
    if blocked_name(TEST_ZONE, rules) or suffix_match(TEST_ZONE, rules["allow"]):
        raise ValueError("The list covers the synthetic DNS test zone")
    if any(ip in rules[kind] for ip in (NEUTRAL_IP, NEUTRAL_IPV6) for kind in rules):
        raise ValueError("The list covers the synthetic upstream address")
    if witness is None:
        witness = next((host for host in hosts if blocked_name(host, rules)), None)
    if witness is None:
        raise ValueError("The list has no observable blocked domain")
    witness_name = encode_name(witness)
    # An ignored exception would let response filtering catch this CNAME.
    exception_replies = {
        kind: (2, rr(QUESTION_OWNER, CNAME, witness_name) + rr(witness_name, kind, payload))
        for kind, payload in BASE_ANSWERS.items()
    }
    subdomain_skips = 0
    for index, host in enumerate(hosts):
        child = "audit-child." + host
        if len(child) > 253:
            child = "x." + host
        for stage, name in (("domain", host), ("subdomain", child)):
            if len(name) > 253:
                subdomain_skips += 1
                continue
            expect = BLOCK if blocked_name(name, rules) else OK
            exception = suffix_match(name, rules["allow"])
            for kind, label in DIRECT_STAGES[stage].items():
                probes.append(Probe(label, name, kind, expect))
                if exception:
                    overrides[(name, kind)] = exception_replies[kind]
        alias = f"cname-{index}.{TEST_ZONE}"
        target = encode_name(host)
        expect = BLOCK if blocked_name(host, rules) else OK
        probes.append(Probe("cname", alias, A, expect, host))
        overrides[(alias, A)] = (2, rr(QUESTION_OWNER, CNAME, target) + rr(target, A, BASE_ANSWERS[A]))
        alias = f"https-{index}.{TEST_ZONE}"
        probes.append(Probe("https_alias", alias, HTTPS, expect, host))
        overrides[(alias, HTTPS)] = (1, rr(QUESTION_OWNER, HTTPS, b"\x00\x00" + target))
    for index, ip in enumerate(addresses):
        expect = BLOCK if str(ip) in rules["block"] and str(ip) not in rules["allow"] else OK
        name = f"ip-{index}.{TEST_ZONE}"
        kind = A if ip.version == 4 else AAAA
        probes.append(Probe("address", name, kind, expect, str(ip)))
        overrides[(name, kind)] = (1, rr(QUESTION_OWNER, kind, ip.packed))
        name = f"hint-{index}.{TEST_ZONE}"
        probes.append(Probe("https_hint", name, HTTPS, expect, str(ip)))
        parameter = 4 if ip.version == 4 else 6
        payload = b"\x00\x01\x00" + struct.pack("!HH", parameter, len(ip.packed)) + ip.packed
        overrides[(name, HTTPS)] = (1, rr(QUESTION_OWNER, HTTPS, payload))
    for kind in TYPES:
        probes.append(Probe("control", f"ordinary.{TEST_ZONE}", kind, OK))
    return probes, overrides, witness, subdomain_skips


class FixtureDNS(socketserver.BaseRequestHandler):
    def handle(self):
        query, udp = self.request
        name, end = read_name(query, 12)
        kind = struct.unpack_from("!H", query, end)[0]
        count, answers = self.server.overrides.get((name.lower(), kind), self.server.default_replies.get(kind, (0, b"")))
        header = query[:2] + struct.pack("!5H", 0x8180, 1, count, 0, 0)
        udp.sendto(header + query[12 : end + 4] + answers, self.client_address)


class FixtureHTTP(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/list.txt":
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(self.server.data)))
        self.end_headers()
        self.wfile.write(self.server.data)

    def log_message(self, *_):
        pass


def run_server(stack, server):
    threading.Thread(target=server.serve_forever, daemon=True).start()
    stack.callback(server.shutdown)


def choose_ports():
    while True:
        with ExitStack() as stack:
            tcp = [stack.enter_context(socket.socket()) for _ in range(3)]
            for sock in tcp:
                sock.bind((LOOPBACK, 0))
            web, dns, native = (sock.getsockname()[1] for sock in tcp)
            try:
                with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
                    udp.bind((LOOPBACK, dns))
            except OSError:
                continue
            return web, dns, native


def api_client(port):
    base = f"http://{LOOPBACK}:{port}"
    opener = build_opener(ProxyHandler({}), HTTPCookieProcessor(CookieJar()))
    headers = {"Content-Type": "application/json", "Origin": base, "X-LynxDNS-Request": "1"}

    def call(path, method="GET", body=None, expect_json=True):
        payload = None if body is None else json.dumps(body).encode()
        with opener.open(Request(base + path, payload, headers, method=method), timeout=15) as response:
            return json.load(response) if expect_json else response.read()

    return call


def poll_ready(probe, title, process):
    deadline = time.monotonic() + 35
    while time.monotonic() < deadline and process.poll() is None:
        try:
            result = probe()
            if result:
                return result
        except OSError:
            pass
        time.sleep(0.1)
    raise RuntimeError(f"{title} did not become ready")


def start_engine(stack, work, binary, engine, web, dns, native, upstream, list_url,
                 cacheless=False, privacy_off=False, test_fallback=False, subscription_limit=0, legacy_index=False,
                 aggregate_stats=False, configure=None):
    cfg = work / "audit.yaml"
    log = stack.enter_context((work / "console.log").open("wb"))
    upstreams = [upstream] if isinstance(upstream, str) else upstream
    if engine == "adguard_home":
        settings = {
            "http": {"address": f"{LOOPBACK}:{web}"},
            "dns": {"bind_hosts": [LOOPBACK], "port": dns, "upstream_dns": upstreams,
                    "ratelimit": 0, "hostsfile_enabled": False, "use_private_ptr_resolvers": False},
            "users": [], "filters": [], "whitelist_filters": [], "user_rules": [],
            "filtering": {"protection_enabled": True, "filtering_enabled": True,
                          "blocking_mode": "nxdomain", "filters_update_interval": 0},
            "querylog": {"enabled": False, "file_enabled": False},
            "statistics": {"enabled": aggregate_stats}, "schema_version": 34,
        }
        if cacheless:
            settings["dns"].update({"cache_enabled": False, "cache_size": 0})
        if test_fallback:
            settings["dns"].update({"upstream_dns": upstreams[:1], "fallback_dns": upstreams[1:], "upstream_timeout": "1s"})
        args = [binary, "-c", str(cfg), "-w", str(work), "--no-check-update"]
    else:
        settings = {
            "server": {"enabled": True, "listen_addr": LOOPBACK, "listen_port": dns},
            "web": {"addr": LOOPBACK, "port": web},
            "api": {"addr": LOOPBACK, "port": native},
            "dns": {"default": "domestic", "domestic": ["udp://" + server for server in upstreams], "remote": [], "bootstrap": []},
            "geo": {"data_dir": str(work / "geo"), "auto_update": False},
            "advanced": {"leak_protection": {"enabled": False}},
            "log": {"file": str(work / "lynxdns.log"), "level": "warn", "query_level": "off"},
        }
        if len(upstreams) > 1:
            settings["advanced"].update({"concurrency": 1, "idle_timeout": 1})
        if privacy_off:
            settings["log"]["query_privacy"] = "off"
        if subscription_limit:
            settings["geo"]["filter_rule_limit"] = subscription_limit
        if legacy_index:
            settings["geo"]["filter_legacy_index"] = True
        if cacheless:
            settings["advanced"]["cache"] = {"enabled": False}
        args = [binary, "-config", str(cfg)]
        password = secrets.token_hex(20)
    if configure is not None:
        configure(settings)
    cfg.write_text(json.dumps(settings), encoding="utf-8")
    if engine == "lynxdns":
        subprocess.run(
            [*args, "-console-set-password"],
            input=password + "\n", text=True, capture_output=True, check=True, timeout=15,
        )
    process = subprocess.Popen(args, cwd=work, stdout=log, stderr=log)

    def stop():
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)

    stack.callback(stop)
    http = api_client(web)
    if engine == "adguard_home":
        try:
            status = poll_ready(lambda: http("/control/status"), engine, process)
        except RuntimeError as exc:
            output = (work / "console.log").read_text(encoding="utf-8", errors="replace")
            raise RuntimeError(f"{exc}\n{output[-3000:]}") from exc
        http("/control/filtering/add_url", "POST", {
            "name": "DNS parity audit", "url": list_url, "whitelist": False,
        }, expect_json=False)

        def get_filter():
            items = http("/control/filtering/status")["filters"]
            return next((row for row in items if row["url"] == list_url and row["enabled"] and row["rules_count"]), None)

        row = poll_ready(get_filter, f"{engine} subscription", process)
        return status["version"], row["rules_count"], None, process

    poll_ready(lambda: http("/", expect_json=False), engine, process)
    http("/web/api/v1/login", "POST", {"username": "root", "password": password})
    status = http("/web/api/v1/version")["data"]
    http("/web/api/v1/geo/filter-lists", "POST", {
        "name": "DNS parity audit", "url": list_url, "kind": "block", "enabled": True,
    })

    def get_filter():
        for row in http("/web/api/v1/geo/filter-lists")["data"]["sources"]:
            if row["url"] != list_url:
                continue
            if row.get("error"):
                raise RuntimeError(f"LynxDNS subscription failed ({row['error']})")
            if row["enabled"] and row["rule_count"] and not row["updating"]:
                return row
        return None

    row = poll_ready(get_filter, f"{engine} subscription", process)
    return status["version"], row["rule_count"], row["id"], process


def classify(reply, tx, probe):
    ident, flags, questions, answers, _, _ = HEADER.unpack_from(reply)
    if ident != tx or not flags & 0x8000 or flags & 0x0200 or questions != 1:
        return ERROR
    name, pos = read_name(reply, HEADER.size)
    if name.lower() != probe.name or struct.unpack_from("!2H", reply, pos) != (probe.kind, 1):
        return ERROR
    rcode = flags & 15
    if rcode == 3 or (rcode == 0 and answers == 0):
        # The fixture gives every query an answer. Both NXDOMAIN and empty
        # NOERROR are intentional blocking modes.
        return BLOCK
    if rcode != 0:
        return ERROR
    pos += 4
    zero_address = False
    for _ in range(answers):
        pos = read_name(reply, pos)[1]
        kind, klass, _, length = RR_HEADER.unpack_from(reply, pos)
        pos += RR_HEADER.size
        if pos + length > len(reply):
            return ERROR
        if klass == 1 and kind == probe.kind:
            if kind not in (A, AAAA) or any(reply[pos : pos + length]):
                return OK
            zero_address = True
        pos += length
    return BLOCK if zero_address else ERROR


def exchange(sock, probe, tx):
    packet = HEADER.pack(tx, 256, 1, 0, 0, 0) + encode_name(probe.name) + struct.pack("!2H", probe.kind, 1)
    for _ in range(3):
        try:
            sock.send(packet)
            deadline = time.monotonic() + 2
            while (remaining := deadline - time.monotonic()) > 0:
                sock.settimeout(remaining)
                reply = sock.recv(8192)
                if len(reply) >= HEADER.size and struct.unpack_from("!H", reply)[0] == tx:
                    return reply, None
        except TimeoutError:
            continue
        except OSError as exc:
            return None, str(exc)
    return None, "No DNS reply after three attempts"


def ask(sock, probe, tx):
    reply, error = exchange(sock, probe, tx)
    if error:
        return ERROR, error
    try:
        verdict = classify(reply, tx, probe)
        if verdict != ERROR:
            return verdict, None
        _, flags, _, answers, _, _ = HEADER.unpack_from(reply)
        return ERROR, f"Unexpected reply (RCODE {flags & 15}, {answers} answers)"
    except (ValueError, IndexError, struct.error) as exc:
        return ERROR, f"Malformed DNS reply ({exc})"


def wire_rdata(reply, kind, start, end):
    content = reply[start:end]
    if kind == A:
        return str(ipaddress.IPv4Address(content))
    if kind == AAAA:
        return str(ipaddress.IPv6Address(content))
    if kind in (CNAME, 2, 12, 39):
        name, pos = read_name(reply, start)
        if pos != end:
            raise ValueError("Invalid domain RDATA length")
        return name.lower()
    if kind == 6:
        master, pos = read_name(reply, start)
        mailbox, pos = read_name(reply, pos)
        if pos + 20 != end:
            raise ValueError("Invalid SOA RDATA length")
        return [master.lower(), mailbox.lower(), *struct.unpack_from("!5I", reply, pos)]
    if kind in (64, HTTPS):
        priority = struct.unpack_from("!H", reply, start)[0]
        target, pos = read_name(reply, start + 2)
        if pos > end:
            raise ValueError("Invalid SVCB/HTTPS RDATA length")
        return [priority, target.lower(), reply[pos:end].hex()]
    return content.hex()


def wire_signature(reply):
    _, flags, questions, answers, authority, additional = HEADER.unpack_from(reply)
    pos = HEADER.size
    for _ in range(questions):
        pos = read_name(reply, pos)[1] + 4
    signature = {"rcode": flags & 15}
    for section, count in (("answer", answers), ("authority", authority), ("additional", additional)):
        records = []
        for _ in range(count):
            owner, pos = read_name(reply, pos)
            kind, klass, ttl, length = RR_HEADER.unpack_from(reply, pos)
            start = pos + RR_HEADER.size
            pos = start + length
            if pos > len(reply):
                raise ValueError("Truncated resource record")
            records.append([owner.lower(), kind, klass, ttl, wire_rdata(reply, kind, start, pos)])
        signature[section] = records
    if pos != len(reply):
        raise ValueError("Unexpected bytes after the final DNS record")
    return signature


def wire_sample_indices(total, limit):
    count = min(total, limit)
    if count <= 1:
        return range(count)
    return tuple(index * (total - 1) // (count - 1) for index in range(count))


def collect_wire_samples(probes, indices, port):
    samples = {}
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.connect((LOOPBACK, port))
        for offset, index in enumerate(indices):
            tx = offset % 65536
            probe = probes[index]
            reply, error = exchange(sock, probe, tx)
            if not error:
                try:
                    if classify(reply, tx, probe) == ERROR:
                        raise ValueError("Unexpected DNS reply")
                    samples[index] = {"wire": wire_signature(reply)}
                    continue
                except (ValueError, IndexError, struct.error) as exc:
                    error = str(exc)
            samples[index] = {"error": error}
    return samples


def compare_wire_samples(probes, indices, results, reference="adguard_home"):
    report = {"samples": len(indices), "different": 0, "errors": 0, "examples": []}
    for index in indices:
        baseline, lynx = (results[engine][index] for engine in (reference, "lynxdns"))
        if "error" in baseline or "error" in lynx:
            report["errors"] += 1
        elif baseline != lynx:
            report["different"] += 1
        else:
            continue
        if len(report["examples"]) < 12:
            report["examples"].append({**probe_details(probes[index]), reference: baseline, "lynxdns": lynx})
    return report


def probe_details(probe):
    details = {"stage": probe.stage, "qname": probe.name, "qtype": TYPES[probe.kind]}
    if probe.target is not None:
        details["target"] = probe.target
    return details


def audit_dns(probes, port, workers, title):
    progress_lock = threading.Lock()
    checked, next_update = 0, 100_000

    def update_progress(count):
        nonlocal checked, next_update
        with progress_lock:
            checked += count
            if checked >= next_update:
                print(f"{title} checked {checked:,}/{len(probes):,}", flush=True)
                next_update += 100_000

    def batch(offset):
        decisions = bytearray()
        errors = []
        pending = 0
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.connect((LOOPBACK, port))
            for index in range(offset, len(probes), workers):
                decision, error = ask(sock, probes[index], (index // workers) % 65536)
                decisions.append(decision)
                if error:
                    errors.append((index, error))
                pending += 1
                if pending == 4096:
                    update_progress(pending)
                    pending = 0
        update_progress(pending)
        return decisions, errors

    print(f"{title} checking {len(probes):,} DNS responses", flush=True)
    with ThreadPoolExecutor(max_workers=workers) as pool:
        chunks = list(pool.map(batch, range(workers)))
    results = bytearray(len(probes))
    errors = []
    for offset, (chunk, failed) in enumerate(chunks):
        results[offset::workers] = chunk
        errors.extend(failed)
    retry_log = []
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.connect((LOOPBACK, port))
        for offset, (index, error) in enumerate(sorted(errors)[:32]):
            retries = [ask(sock, probes[index], 2 * offset + i) for i in range(2)]
            if retries[0] == retries[1] and retries[0][0] != ERROR:
                results[index] = retries[0][0]
            retry_log.append({**probe_details(probes[index]), "initial_error": error,
                              "retries": [{"decision": verdict_name(decision), "error": message}
                                          for decision, message in retries]})
    return results, {"initial_errors": len(errors), "retested": retry_log}


def verdict_name(value):
    return {ERROR: "error", OK: "allow", BLOCK: "block"}[value]


def audit_cache(path, expected):
    with gzip.open(path, "rt", encoding="utf-8") as cache:
        actual = json.load(cache)
    if "text" in actual:
        actual, _, _, _ = inventory(base64.b64decode(actual["text"], validate=True))
    report = {}
    for kind, entries in expected.items():
        published = actual[kind]
        missing = entries.keys() - published.keys()
        extra = published.keys() - entries.keys()
        wrong = [key for key in entries.keys() & published.keys() if entries[key] != published[key]]
        report[kind] = {"expected": len(entries), "loaded": len(published), "missing": len(missing),
                        "extra": len(extra), "incorrect_flags": len(wrong),
                        "examples": sorted(missing | extra | set(wrong))[:8]}
    return report


def run(args):
    data = args.list.read_bytes()
    rules, hosts, addresses, snapshot = inventory(data)
    selected_hosts = spread_sample(hosts, args.max_targets)
    selected_addresses = spread_sample(addresses, args.max_targets)
    witness = next((host for host in hosts if blocked_name(host, rules)), None)
    probes, overrides, witness, skipped = make_probes(rules, selected_hosts, selected_addresses, witness)
    total = len(rules["block"]) + len(rules["allow"])
    sha = hashlib.sha256(data).hexdigest()
    print(f"{snapshot or args.list.name} {total:,} rules SHA256 {sha}", flush=True)
    report = {
        "snapshot": snapshot, "sha256": sha, "rules": total,
        "block_rules": len(rules["block"]), "exception_rules": len(rules["allow"]),
        "domain_targets": len(hosts), "ip_targets": len(addresses),
        "sampled_domain_targets": len(selected_hosts), "sampled_ip_targets": len(selected_addresses),
        "dns_cases_per_engine": len(probes),
        "unrepresentable_subdomains": skipped,
        "engines": {}, "dns_by_stage": {}, "examples": [],
    }
    results = {}
    wire_results = {}
    wire_indices = wire_sample_indices(len(probes), args.wire_samples or (32 if args.strict_wire else 0))
    reference, reference_engine, reference_binary = (
        ("adguard_home", "adguard_home", args.adguardhome) if args.adguardhome
        else ("baseline_lynxdns", "lynxdns", args.baseline_lynxdns)
    )
    with ExitStack() as stack:
        upstream = stack.enter_context(socketserver.UDPServer((LOOPBACK, 0), FixtureDNS))
        upstream.overrides = overrides
        upstream.default_replies = {
            kind: (1, rr(QUESTION_OWNER, kind, payload)) for kind, payload in BASE_ANSWERS.items()
        }
        listing = stack.enter_context(ThreadingHTTPServer((LOOPBACK, 0), FixtureHTTP))
        listing.data = data
        run_server(stack, upstream)
        run_server(stack, listing)
        list_url = f"http://{LOOPBACK}:{listing.server_port}/list.txt"
        upstream_address = f"{LOOPBACK}:{upstream.server_address[1]}"
        for label, engine, binary in ((reference, reference_engine, reference_binary), ("lynxdns", "lynxdns", args.lynxdns)):
            with ExitStack() as sub:
                work = Path(sub.enter_context(tempfile.TemporaryDirectory(prefix="dns-filter-audit-")))
                web, dns, native = choose_ports()
                version, loaded, ident, process = start_engine(
                    sub, work, str(binary.resolve()), engine, web, dns, native, upstream_address, list_url,
                    cacheless=bool(wire_indices),
                )
                # Rule counters can update before the new matcher answers queries.
                with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
                    sock.connect((LOOPBACK, dns))
                    poll_ready(lambda: ask(sock, Probe("ready", witness, A, BLOCK), 17)[0] == BLOCK,
                               f"{label} DNS filter", process)
                with binary.open("rb") as stream:
                    binary_sha = hashlib.file_digest(stream, "sha256").hexdigest()
                report["engines"][label] = {"version": version, "loaded_rules": loaded, "binary_sha256": binary_sha}
                print(f"{label} {version} loaded {loaded:,} rules", flush=True)
                if engine == "lynxdns":
                    report[f"{label}_rule_inventory"] = audit_cache(
                        work / "filter-lists" / (ident + ".json.gz"), rules,
                    )
                if wire_indices:
                    wire_results[label] = collect_wire_samples(probes, wire_indices, dns)
                results[label], retry_details = audit_dns(probes, dns, args.workers, label)
                report["engines"][label].update(retry_details)
    inventory_complete = all(engine["loaded_rules"] == total for engine in report["engines"].values())
    inventory_complete &= all(not (x["missing"] or x["extra"] or x["incorrect_flags"])
                              for x in report["lynxdns_rule_inventory"].values())
    if reference_engine == "lynxdns":
        inventory_complete &= all(not (x["missing"] or x["extra"] or x["incorrect_flags"])
                                  for x in report[f"{reference}_rule_inventory"].values())
    for index, probe in enumerate(probes):
        baseline, lynx = (results[e][index] for e in (reference, "lynxdns"))
        stage = report["dns_by_stage"].setdefault(probe.stage, Counter())
        stage["cases"] += 1
        stage["expected_blocked"] += probe.expected == BLOCK
        stage[f"{reference}_blocked"] += baseline == BLOCK
        stage["lynxdns_blocked"] += lynx == BLOCK
        stage[f"only_{reference}_blocked"] += baseline == BLOCK and lynx == OK
        stage["only_lynxdns_blocked"] += lynx == BLOCK and baseline == OK
        stage[f"{reference}_unexpected"] += baseline != probe.expected
        stage["lynxdns_unexpected"] += lynx != probe.expected
        stage["unexpected"] += baseline != probe.expected or lynx != probe.expected
        stage["errors"] += baseline == ERROR or lynx == ERROR
        if len(report["examples"]) < 12 and (baseline != probe.expected or lynx != probe.expected):
            report["examples"].append({**probe_details(probe), "expected": verdict_name(probe.expected),
                reference: verdict_name(baseline), "lynxdns": verdict_name(lynx)})
    stages = report["dns_by_stage"].values()
    for stage in stages:
        stage["different"] = stage[f"only_{reference}_blocked"] + stage["only_lynxdns_blocked"]
    report["inventory_complete"] = inventory_complete
    report["semantic_passed"] = inventory_complete and all(not stage["unexpected"] for stage in stages)
    report["passed"] = report["semantic_passed"]
    if wire_indices:
        wire = compare_wire_samples(probes, wire_indices, wire_results, reference)
        report["wire"] = wire
        if args.strict_wire:
            report["passed"] = report["passed"] and wire["different"] == 0 and wire["errors"] == 0
    print(json.dumps(report, indent=2, ensure_ascii=False))
    if args.report:
        args.report.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return 0 if report["passed"] else 1


def spread_sample(values, limit):
    if not limit or len(values) <= limit:
        return values
    return [values[i * len(values) // limit] for i in range(limit)]


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--list", type=Path, required=True, help="Pinned Adblock DNS list snapshot")
    cli.add_argument("--lynxdns", type=Path, required=True, help="LynxDNS executable")
    reference = cli.add_mutually_exclusive_group(required=True)
    reference.add_argument("--adguardhome", type=Path, help="AdGuard Home executable")
    reference.add_argument("--baseline-lynxdns", type=Path, help="Older LynxDNS executable for an exact regression comparison")
    cli.add_argument("--workers", type=int, default=16, help="Concurrent DNS probes per engine")
    cli.add_argument("--max-targets", type=int, default=0, help="Sample this many DNS targets per address category while auditing the full inventory")
    cli.add_argument("--wire-samples", type=int, default=0, help="Sample exact DNS records and TTLs with caching disabled")
    cli.add_argument("--strict-wire", action="store_true", help="Require matching wire samples, using 32 if no sample count is set")
    cli.add_argument("--report", type=Path, help="Write the JSON result to a file")
    args = cli.parse_args()
    if args.workers < 1:
        cli.error("--workers must be positive")
    if args.wire_samples < 0 or args.max_targets < 0:
        cli.error("sample counts must not be negative")
    raise SystemExit(run(args))
