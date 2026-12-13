"""Run a same-host UDP DNS benchmark with two local fixture upstreams."""

import argparse
import ctypes
import hashlib
import importlib.util
import json
import os
import platform
import socket
import socketserver
import statistics
import struct
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from pathlib import Path

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("dns_service_fixtures", Path(__file__).with_name("audit-dns-filter-parity.py"))
fixture = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = fixture
spec.loader.exec_module(fixture)


class CountedDNS(fixture.FixtureDNS):
    def handle(self):
        self.server.requests += 1
        if not self.server.failing:
            return super().handle()


class ExternalUpstream:
    def __init__(self, stack, binary):
        process = subprocess.Popen([str(binary.resolve()), "-upstream"], stdout=subprocess.PIPE, text=True)

        def stop():
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=10)
            process.stdout.close()

        stack.callback(stop)
        ready = json.loads(process.stdout.readline())
        self.server_address = fixture.LOOPBACK, ready["udp_port"]
        self.control = fixture.api_client(ready["control_port"])

    @property
    def requests(self):
        return self.control("/")["requests"]

    @property
    def failing(self):
        return self.control("/")["silent"]

    @failing.setter
    def failing(self, value):
        self.control("/", "POST", {"silent": value})


def upstream(stack, driver=None):
    if driver:
        return ExternalUpstream(stack, driver)
    server = stack.enter_context(socketserver.UDPServer((fixture.LOOPBACK, 0), CountedDNS))
    server.requests = 0
    server.failing = False
    server.overrides = {}
    server.default_replies = {
        fixture.A: (1, fixture.rr(fixture.QUESTION_OWNER, fixture.A, fixture.BASE_ANSWERS[fixture.A])),
    }
    fixture.run_server(stack, server)
    return server


def endpoint(server):
    return f"{fixture.LOOPBACK}:{server.server_address[1]}"


def query(sock, name, tx, expected=fixture.OK, timeout=5):
    start = time.perf_counter_ns()
    probe = fixture.Probe("throughput", name, fixture.A, expected)
    packet = fixture.HEADER.pack(tx, 256, 1, 0, 0, 0) + fixture.encode_name(name) + struct.pack("!2H", fixture.A, 1)
    deadline = time.monotonic() + timeout
    try:
        sock.send(packet)
        while (remaining := deadline - time.monotonic()) > 0:
            sock.settimeout(remaining)
            reply = sock.recv(8192)
            if len(reply) >= fixture.HEADER.size and struct.unpack_from("!H", reply)[0] == tx:
                return (time.perf_counter_ns() - start) / 1_000_000, fixture.classify(reply, tx, probe) == expected
    except (OSError, ValueError, struct.error):
        pass
    return (time.perf_counter_ns() - start) / 1_000_000, False


def process_usage(pid):
    if sys.platform.startswith("linux"):
        fields = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
        cpu = (int(fields[11]) + int(fields[12])) / os.sysconf("SC_CLK_TCK")
        return cpu, int(fields[21]) * os.sysconf("SC_PAGE_SIZE")
    if sys.platform == "win32":
        from ctypes import wintypes as win

        class Counters(ctypes.Structure):
            _fields_ = [("size", win.DWORD), ("faults", win.DWORD), ("values", ctypes.c_size_t * 8)]

        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.OpenProcess.argtypes = [win.DWORD, win.BOOL, win.DWORD]
        kernel.OpenProcess.restype = win.HANDLE
        kernel.GetProcessTimes.argtypes = [win.HANDLE, *([ctypes.POINTER(win.FILETIME)] * 4)]
        kernel.K32GetProcessMemoryInfo.argtypes = [win.HANDLE, ctypes.POINTER(Counters), win.DWORD]
        kernel.CloseHandle.argtypes = [win.HANDLE]
        handle = kernel.OpenProcess(0x0410, False, pid)
        if not handle:
            return None, None
        try:
            stamp = [win.FILETIME() for _ in range(4)]
            cpu = (sum((t.dwHighDateTime << 32) | t.dwLowDateTime for t in stamp[2:]) / 10_000_000
                   if kernel.GetProcessTimes(handle, *(ctypes.byref(t) for t in stamp)) else None)
            counters = Counters(size=ctypes.sizeof(Counters))
            rss = counters.values[1] if kernel.K32GetProcessMemoryInfo(handle, ctypes.byref(counters), counters.size) else None
            return cpu, rss
        finally:
            kernel.CloseHandle(handle)
    return None, None


def trial(dns_port, upstream_server, mode, workers, count, rule_count, round_number, pid, target_qps, driver):
    initial = upstream_server.requests
    cpu_before, _ = process_usage(pid)
    if driver:
        flags = ["-address", f"{fixture.LOOPBACK}:{dns_port}", "-mode", mode, "-workers", str(workers),
                 "-queries", str(count), "-rules", str(rule_count), "-rate", str(target_qps)]
        result = subprocess.run([str(driver.resolve()), *flags], text=True, capture_output=True,
                                check=True, timeout=max(120, count / max(target_qps, 1) + 30) if target_qps else 120)
        measured = json.loads(result.stdout)
        cpu_after, rss_after = process_usage(pid)
        return {"round": round_number, "mode": mode, "queries": count,
                "upstream_per_query": (upstream_server.requests - initial) / count,
                "cpu_ms_per_query": round((cpu_after - cpu_before) * 1000 / count, 5) if cpu_before is not None and cpu_after is not None else None,
                "rss_after_bytes": rss_after, **measured}
    scheduled_start = time.perf_counter() + (0.1 if target_qps else 0)

    def run_query(sock, i):
        when = scheduled_start + i / target_qps if target_qps else None
        if when is not None and (delay := when - time.perf_counter()) > 0:
            time.sleep(delay)
        if mode == "block":
            duration, ok = query(sock, f"blocked-{i % rule_count}.fixture.test", i % 65536, fixture.BLOCK)
        else:
            name = "hot.bench.test" if mode == "cache" else f"cold-{i}.bench.test"
            duration, ok = query(sock, name, i % 65536)
        if when is not None:
            duration = (time.perf_counter() - when) * 1000
        return duration, ok

    def worker(offset):
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.connect((fixture.LOOPBACK, dns_port))
            return [run_query(sock, i) for i in range(offset, count, workers)]
    with ThreadPoolExecutor(max_workers=workers) as pool:
        outcomes = [item for batch in pool.map(worker, range(workers)) for item in batch]
    elapsed = time.perf_counter() - scheduled_start
    cpu_after, rss_after = process_usage(pid)
    timings = sorted(duration for duration, ok in outcomes if ok)
    result = {
        "round": round_number, "mode": mode, "queries": count, "errors": count - len(timings),
        "qps": round(len(timings) / elapsed, 1),
        "upstream_per_query": (upstream_server.requests - initial) / count,
        "cpu_ms_per_query": round((cpu_after - cpu_before) * 1000 / count, 5) if cpu_before is not None and cpu_after is not None else None,
        "rss_after_bytes": rss_after,
    }
    for p in (50, 95, 99):
        result[f"p{p}_ms"] = round(timings[(p * len(timings) + 99) // 100 - 1], 3) if timings else None
    return result


def run_engine(stack, label, binary, upstreams, list_url, rule_count, aggregate_stats=True):
    work = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="dns-service-bench-")))
    web, dns_port, native = fixture.choose_ports()
    address = endpoint(upstreams[0]) if len(upstreams) == 1 else list(map(endpoint, upstreams))
    version, loaded, _, process = fixture.start_engine(
        stack, work, str(binary.resolve()), label, web, dns_port, native, address, list_url,
        privacy_off=True, test_fallback=len(upstreams) > 1,
        subscription_limit=rule_count if rule_count > 500_000 else 0,
        aggregate_stats=aggregate_stats,
    )
    if loaded != rule_count:
        raise RuntimeError(f"{label} loaded {loaded} of {rule_count} rules")
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.connect((fixture.LOOPBACK, dns_port))
        witness = fixture.Probe("rule loaded", f"blocked-{loaded - 1}.fixture.test", fixture.A, fixture.BLOCK)
        fixture.poll_ready(lambda: fixture.ask(sock, witness, 3)[0] == fixture.BLOCK,
                           f"{label} last subscription rule", process)
    return version, dns_port, process


def summarize(trials, modes):
    summary = {}
    for mode in modes:
        rows = [row for row in trials if row["mode"] == mode]
        values = {k: [row[k] for row in rows if row[k] is not None]
                  for k in ("qps", "p50_ms", "p95_ms", "p99_ms", "upstream_per_query", "cpu_ms_per_query", "rss_after_bytes")}
        summary[mode] = {"queries": sum(row["queries"] for row in rows), "errors": sum(row["errors"] for row in rows)}
        for k, data in values.items():
            summary[mode][f"median_{k}"] = round(statistics.median(data), 3) if data else None
        summary[mode]["min_qps"] = min(values["qps"])
        summary[mode]["max_qps"] = max(values["qps"])
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--lynxdns", type=Path, required=True)
    parser.add_argument("--adguardhome", type=Path, required=True)
    parser.add_argument("--queries", type=int, default=2000, help="Requests in each hot/cold run")
    parser.add_argument("--workers", type=int, default=8, help="Parallel closed-loop clients")
    parser.add_argument("--rules", type=int, default=1, help="Unique subscription rules to load in both engines")
    parser.add_argument("--rounds", type=int, default=1, help="Repeat each scenario, alternating the engine order")
    parser.add_argument("--modes", nargs="+", choices=("cache", "cold", "block"), default=("cache", "cold", "block"))
    parser.add_argument("--adguard-no-statistics", action="store_true", help="Turn off AdGuard Home aggregate statistics for a diagnostic run")
    parser.add_argument("--target-qps", type=int, default=0, help="Uniform scheduled arrival rate. Zero runs closed-loop clients.")
    parser.add_argument("--load-driver", type=Path, help="Use the Go DNS load driver and a separate upstream process")
    parser.add_argument("--report", type=Path, required=True)
    args = parser.parse_args()
    if args.workers < 1 or args.queries < args.workers:
        parser.error("queries must be at least workers, and workers must be positive")
    if args.rules < 1 or args.rounds < 1 or args.target_qps < 0 or len(set(args.modes)) != len(args.modes):
        parser.error("rules and rounds must be positive, and modes must be unique")
    rules = "".join(f"||blocked-{index}.fixture.test^\n" for index in range(args.rules)).encode("ascii")
    report = {
        "platform": platform.platform(), "cpu": platform.processor(), "workers": args.workers,
        "rules": args.rules, "rules_sha256": hashlib.sha256(rules).hexdigest(),
        "query_history": "disabled", "rounds": args.rounds, "query_retries": 0,
        "target_qps": args.target_qps or None,
        "load_driver": "go, isolated upstream" if args.load_driver else "python, shared process",
        "gomaxprocs_override": os.environ.get("GOMAXPROCS"),
        "aggregate_statistics": {"lynxdns": "identity-free totals", "adguard_home": not args.adguard_no_statistics},
        "failover_scenario": "preferred upstream stops answering", "engines": {},
    }
    with ExitStack() as stack:
        listing = stack.enter_context(fixture.ThreadingHTTPServer((fixture.LOOPBACK, 0), fixture.FixtureHTTP))
        listing.data = rules
        fixture.run_server(stack, listing)
        list_url = f"http://{fixture.LOOPBACK}:{listing.server_port}/list.txt"
        engines = [("adguard_home", args.adguardhome), ("lynxdns", args.lynxdns)]
        for label, binary in engines:
            with binary.open("rb") as stream:
                sha = hashlib.file_digest(stream, "sha256").hexdigest()
            toolchain = None
            try:
                version_meta = subprocess.run(["go", "version", str(binary.resolve())], capture_output=True, text=True, timeout=5)
                if version_meta.returncode == 0:
                    toolchain = version_meta.stdout.strip().split(": ")[-1]
            except (OSError, subprocess.TimeoutExpired):
                pass
            report["engines"][label] = {"binary_sha256": sha, "compiler": toolchain, "trials": []}
        aggregate = not args.adguard_no_statistics
        for step in range(args.rounds):
            order = reversed(engines) if step % 2 else engines
            for label, binary in order:
                with ExitStack() as trial_stack:
                    healthy = upstream(trial_stack, args.load_driver)
                    version, dns_port, process = run_engine(trial_stack, label, binary, [healthy], list_url, args.rules, aggregate)
                    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
                        sock.connect((fixture.LOOPBACK, dns_port))
                        if not query(sock, "hot.bench.test", 1)[1]:
                            raise RuntimeError(f"could not warm {label}")
                    engine = report["engines"][label]
                    engine["version"] = version
                    engine["trials"].extend(trial(dns_port, healthy, mode, args.workers, args.queries, args.rules, step + 1, process.pid, args.target_qps, args.load_driver)
                                            for mode in args.modes)
        for label, binary in engines:
            with ExitStack() as failure_stack:
                primary, healthy = upstream(failure_stack, args.load_driver), upstream(failure_stack, args.load_driver)
                _, dns_port, _ = run_engine(failure_stack, label, binary, [primary, healthy], list_url, args.rules, aggregate)
                with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
                    sock.connect((fixture.LOOPBACK, dns_port))
                    before = primary.requests, healthy.requests
                    if not query(sock, "before-failure.bench.test", 7)[1] or (primary.requests, healthy.requests) != (before[0] + 1, before[1]):
                        raise RuntimeError(f"{label} did not exclusively use the preferred upstream before the failure")
                    initial = primary.requests, healthy.requests
                    primary.failing = True
                    delay, success = query(sock, "failover.bench.test", 8)
                failover = {
                    "answered": success, "response_ms": round(delay, 3),
                    "failed_upstream_requests": primary.requests - initial[0],
                    "healthy_upstream_requests": healthy.requests - initial[1],
                }
            engine = report["engines"][label]
            engine["failover"] = failover
            engine["summary"] = summarize(engine["trials"], args.modes)
    text = json.dumps(report, indent=2)
    args.report.write_text(text + "\n", encoding="utf-8")
    print(text)
    return 0 if all(engine["failover"]["answered"] and all(not run["errors"] for run in engine["trials"])
                    for engine in report["engines"].values()) else 1


if __name__ == "__main__":
    raise SystemExit(main())
