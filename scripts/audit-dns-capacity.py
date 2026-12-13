"""Exercise subscription load, live replacement, download failure and restart."""

import argparse
import ctypes
import hashlib
import importlib.util
import json
import platform
import socket
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("dns_capacity_fixture", Path(__file__).with_name("audit-dns-filter-parity.py"))
fixture = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = fixture
spec.loader.exec_module(fixture)


class Listings(fixture.BaseHTTPRequestHandler):
    def do_GET(self):
        body = self.server.lists.get(self.path)
        if body is None:
            self.send_error(503)
            return
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, _format, *_args):
        pass


def working_set(pid):
    if sys.platform.startswith("linux"):
        for line in Path(f"/proc/{pid}/status").read_text().splitlines():
            if line.startswith("VmRSS:"):
                return int(line.split()[1]) * 1024
    elif sys.platform == "win32":
        from ctypes import wintypes as win

        class Counters(ctypes.Structure):
            _fields_ = [("size", win.DWORD), ("faults", win.DWORD), ("values", ctypes.c_size_t * 8)]

        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.OpenProcess.argtypes = [win.DWORD, win.BOOL, win.DWORD]
        kernel.OpenProcess.restype = win.HANDLE
        kernel.K32GetProcessMemoryInfo.argtypes = [win.HANDLE, ctypes.POINTER(Counters), win.DWORD]
        kernel.CloseHandle.argtypes = [win.HANDLE]
        handle = kernel.OpenProcess(0x0410, False, pid)
        if not handle:
            return None
        try:
            counters = Counters(size=ctypes.sizeof(Counters))
            if kernel.K32GetProcessMemoryInfo(handle, ctypes.byref(counters), counters.size):
                return counters.values[1]
        finally:
            kernel.CloseHandle(handle)
    return None


def make_rules(source, count, common, revision):
    shared = "||stable.capacity.test^\n" + "".join(f"||shared-{i}.capacity.test^\n" for i in range(1, common))
    names = (f"r{source}-{i}.{revision}.capacity.test" for i in range(count - common))
    return (shared + "".join(f"||{name}^\n" for name in names)).encode(), f"r{source}-{count-common-1}.{revision}.capacity.test"


def measure(args):
    counts = [args.rules // args.sources + (i < args.rules % args.sources) for i in range(args.sources)]
    original = [make_rules(i, count, args.shared_per_source, "before") for i, count in enumerate(counts)]
    replacement, last_new = make_rules(0, counts[0], args.shared_per_source, "after")
    with ExitStack() as stack:
        work = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="lynx-capacity-")))
        http_fixture = stack.enter_context(fixture.ThreadingHTTPServer((fixture.LOOPBACK, 0), Listings))
        http_fixture.lists = {f"/{i}": body for i, (body, _) in enumerate(original)}
        fixture.run_server(stack, http_fixture)
        upstream = stack.enter_context(fixture.socketserver.UDPServer((fixture.LOOPBACK, 0), fixture.FixtureDNS))
        upstream.overrides = {}
        upstream.default_replies = {fixture.A: (1, fixture.rr(fixture.QUESTION_OWNER, fixture.A, fixture.BASE_ANSWERS[fixture.A]))}
        fixture.run_server(stack, upstream)
        web, dns_port, native = fixture.choose_ports()
        cfg = work / "config.yaml"
        cfg.write_text(json.dumps({
            "server": {"enabled": True, "listen_addr": fixture.LOOPBACK, "listen_port": dns_port},
            "web": {"addr": fixture.LOOPBACK, "port": web}, "api": {"addr": fixture.LOOPBACK, "port": native},
            "dns": {"default": "domestic", "domestic": [f"udp://{fixture.LOOPBACK}:{upstream.server_address[1]}"], "remote": [], "bootstrap": []},
            "geo": {"data_dir": str(work / "geo"), "auto_update": False, "filter_rule_limit": args.rules},
            "log": {"level": "warn", "query_level": "off", "query_privacy": "off", "file": str(work / "run.log")},
        }), encoding="utf-8")
        command = [str(args.lynxdns.resolve()), "-config", str(cfg)]
        password = fixture.secrets.token_hex(20)
        subprocess.run([*command, "-console-set-password"], input=password + "\n", text=True,
                       capture_output=True, check=True, timeout=15)
        path = "/web/api/v1/geo/filter-lists"

        def stop(process):
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=10)

        def start():
            start_time = time.perf_counter()
            log = stack.enter_context((work / "console.log").open("ab"))
            process = subprocess.Popen(command, cwd=work, stdout=log, stderr=log)
            stack.callback(stop, process)
            http = fixture.api_client(web)
            fixture.poll_ready(lambda: http("/", expect_json=False), "capacity console", process)
            http("/web/api/v1/login", "POST", {"username": "root", "password": password})
            return process, http, round(time.perf_counter() - start_time, 3)

        process, http, _ = start()
        sock = stack.enter_context(socket.socket(socket.AF_INET, socket.SOCK_DGRAM))
        sock.connect((fixture.LOOPBACK, dns_port))
        tx = 0

        def check(name, expected=fixture.BLOCK):
            nonlocal tx
            tx += 1
            observed, err = fixture.ask(sock, fixture.Probe("capacity", name, fixture.A, expected), tx % 65536)
            if observed != expected or err:
                raise RuntimeError(f"{name}: expected {expected}, got {observed} ({err})")

        def active():
            state = http(path)["data"]
            if any(item.get("error") for item in state["sources"]):
                raise RuntimeError(f"subscription failed: {state['sources']}")
            return state if state["usage"]["active_rules"] == args.rules and not any(s["updating"] for s in state["sources"]) else None

        load_start = time.perf_counter()
        load_peak = working_set(process.pid) or 0
        for i in range(args.sources):
            url = f"http://{fixture.LOOPBACK}:{http_fixture.server_port}/{i}"
            http(path, "POST", {"name": f"Fixture {i}", "url": url, "kind": "block", "enabled": True})

        def loaded():
            nonlocal load_peak
            load_peak = max(load_peak, working_set(process.pid) or 0)
            return active()

        state = fixture.poll_ready(loaded, "load capacity", process)
        load_seconds = round(time.perf_counter() - load_start, 3)
        expected_unique = args.rules - args.shared_per_source * (args.sources - 1)
        if state["usage"].get("unique_plain_rules") != expected_unique:
            raise RuntimeError(f"wrong shared-key count: {state['usage']}")
        for _, last in original:
            check(last)
        source = state["sources"][0]
        update_peak = working_set(process.pid) or 0
        update_start = time.perf_counter()
        live_probes = 0
        http_fixture.lists["/0"] = replacement
        http(path + "/refresh", "POST", {"id": source["id"]})

        def updated():
            nonlocal update_peak, live_probes
            update_peak = max(update_peak, working_set(process.pid) or 0)
            check("stable.capacity.test")
            live_probes += 1
            visible = active()
            return visible if visible and visible["sources"][0]["updated_at"] != source["updated_at"] else None

        state = fixture.poll_ready(updated, "replace active source", process)
        update_seconds = round(time.perf_counter() - update_start, 3)
        check(last_new)
        check(original[0][1], fixture.OK)
        del http_fixture.lists["/0"]
        http(path + "/refresh", "POST", {"id": source["id"]})
        fixture.poll_ready(lambda: any(s.get("error") == "download_failed" and not s["updating"]
                                        for s in http(path)["data"]["sources"]), "failed update", process)
        check(last_new)
        stop(process)
        process, http, restart_seconds = start()
        # The source URL remains unavailable throughout restart.
        fixture.poll_ready(active, "offline restart from committed cache", process)
        check(last_new)
        check(original[0][1], fixture.OK)
        return {"platform": platform.platform(), "cpu": platform.processor(), "rules": args.rules, "sources": counts,
                "original_sha256": [hashlib.sha256(body).hexdigest() for body, _ in original],
                "replacement_sha256": hashlib.sha256(replacement).hexdigest(), "usage": state["usage"],
                "load_seconds": load_seconds, "sampled_load_peak_bytes": load_peak or None, "update_seconds": update_seconds,
                "sampled_update_peak_bytes": update_peak or None, "live_probes": live_probes,
                "failed_update_preserved_rules": True, "offline_restart_seconds": restart_seconds}


def main():
    cmd = argparse.ArgumentParser(description=__doc__)
    cmd.add_argument("--lynxdns", type=Path, required=True)
    cmd.add_argument("--rules", type=int, required=True)
    cmd.add_argument("--sources", type=int, default=1)
    cmd.add_argument("--shared-per-source", type=int, default=1)
    cmd.add_argument("--report", type=Path, required=True)
    args = cmd.parse_args()
    if not 1 <= args.sources <= 24 or not 1 <= args.rules <= 1_000_000 or not 1 <= args.shared_per_source < args.rules // args.sources:
        cmd.error("each source needs one shared rule and at least one distinct rule")
    result = measure(args)
    text = json.dumps(result, indent=2) + "\n"
    args.report.write_text(text, encoding="utf-8")
    print(text, end="")


if __name__ == "__main__":
    main()
