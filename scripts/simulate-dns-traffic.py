"""Send a paced browsing workload to a private LynxDNS test resolver."""

import argparse
from collections import Counter
import heapq
from ipaddress import IPv4Address, IPv4Network
import json
from random import Random
import socket
import struct
import time


LAB_NETWORKS = tuple(map(IPv4Network, ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8")))
SUFFIX = "browse.lab.test"
PUBLIC_PROFILES = (
    ("www.wikipedia.org", "en.wikipedia.org", "upload.wikimedia.org", "commons.wikimedia.org"),
    ("www.jd.com", "item.jd.com", "img10.360buyimg.com", "search.jd.com"),
    ("www.bilibili.com", "api.bilibili.com", "i0.hdslb.com", "s1.hdslb.com"),
    ("web.wechat.com", "res.wx.qq.com", "wx.qq.com", "mp.weixin.qq.com"),
)
LOCAL_PROFILES = (
    ("www.news", "static.news", "images.cdn", "api.news", "fonts.cdn"),
    ("www.shop", "api.shop", "images.cdn", "static.shop", "checkout.shop"),
    ("www.video", "manifest.video", "segments.video", "images.cdn", "api.video"),
    ("web.chat", "api.chat", "media.chat", "push.chat"),
)
LOCAL_PROFILES = tuple(tuple(f"{name}.{SUFFIX}" for name in profile) for profile in LOCAL_PROFILES)
QTYPES = {"A": 1, "AAAA": 28}
RCODES = {1: "FORMERR", 2: "SERVFAIL", 3: "NXDOMAIN", 4: "NOTIMP", 5: "REFUSED"}
MIN_INTERVAL = 0.2  # At most five queries per second globally, including during bursts.


def read_exact(sock, size):
    data = bytearray()
    while len(data) < size:
        part = sock.recv(size - len(data))
        if not part:
            raise ValueError("incomplete TCP response")
        data.extend(part)
    return data


def query(target, host, qtype, tcp, ident, timeout):
    name = b"".join(bytes([len(label)]) + label.encode("ascii") for label in host.split(".")) + b"\0"
    packet = struct.pack("!6H", ident, 0x0100, 1, 0, 0, 0) + name + struct.pack("!2H", QTYPES[qtype], 1)
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM if tcp else socket.SOCK_DGRAM) as sock:
        sock.settimeout(timeout)
        sock.connect(target)
        if tcp:
            sock.sendall(struct.pack("!H", len(packet)) + packet)
            size = struct.unpack("!H", read_exact(sock, 2))[0]
            reply = read_exact(sock, size)
        else:
            sock.send(packet)
            reply = sock.recv(65535)
    if len(reply) < 12:
        raise ValueError("incomplete DNS header")
    response_id, flags, _, answers, _, _ = struct.unpack_from("!6H", reply)
    if response_id != ident or not (flags & 0x8000):
        raise ValueError("unexpected DNS header")
    if flags & 0x0200:
        return "TRUNCATED"
    rcode = flags & 15
    if rcode:
        return RCODES.get(rcode, f"RCODE_{rcode}")
    return "NOERROR_ANSWER" if answers else "NOERROR_EMPTY"


def page_events(profile, background, visit, rng):
    hosts = profile if visit % 3 == 0 else profile[:-1]
    for i, name in enumerate(hosts):
        offset = i * rng.uniform(0.08, 0.18)
        yield offset, name, "A"
        if not i or rng.random() < 0.5:
            yield offset + 0.04, name, "AAAA"
    yield rng.uniform(1.8, 4.5), rng.choice(background), "A"


def report(event, started, counts, protocols, types, latency_sum):
    total = sum(counts.values())
    replies = total - sum(counts[k] for k in ("TIMEOUT", "IO_ERROR", "INVALID_RESPONSE"))
    print(json.dumps({"event": event, "elapsed_s": round(time.monotonic() - started, 1), "attempted": total,
                      "outcomes": dict(sorted(counts.items())), "transport": dict(protocols), "types": dict(types),
                      "mean_reply_ms": round(latency_sum / replies, 2) if replies else None}), flush=True)


def run(target, duration, clients, seed, local_fixture):
    rng = Random(seed)
    profiles = LOCAL_PROFILES if local_fixture else PUBLIC_PROFILES
    background = tuple(profile[1] for profile in profiles)
    started = time.monotonic()
    finish = started + duration
    events = [(started + 1.25 * client, client, 0, "", "") for client in range(clients)]
    heapq.heapify(events)
    next_query = started
    next_report = started + 5
    counts, protocols, types = Counter(), Counter(), Counter()
    latency_sum = 0.0
    print(json.dumps({"event": "start", "server": f"{target[0]}:{target[1]}", "duration_s": duration,
                      "sessions": clients, "seed": seed, "domains": "local_fixture" if local_fixture else "public"}), flush=True)
    try:
        while events:
            when, client, visit, host, qtype = events[0]
            now = time.monotonic()
            if now >= finish:
                break
            if now >= next_report:
                report("progress", started, counts, protocols, types, latency_sum)
                next_report = now + 5
            due = max(when, next_query) if host else when
            if due > now:
                time.sleep(min(due, next_report, finish) - now)
                continue
            heapq.heappop(events)
            if not host:
                # Sessions revisit sites, occasionally switching, with busier and quieter periods.
                profile = profiles[(client + visit // 3) % len(profiles)]
                for offset, name, kind in page_events(profile, background, visit, rng):
                    heapq.heappush(events, (now + offset, client, visit, name, kind))
                busy = (now - started) % 60 < 30
                pause = rng.uniform(6, 11) if busy else rng.uniform(14, 22)
                heapq.heappush(events, (now + pause, client, visit + 1, "", ""))
                continue
            tcp = rng.random() < 0.08
            protocols["TCP" if tcp else "UDP"] += 1
            types[qtype] += 1
            sent = time.monotonic()
            next_query = sent + MIN_INTERVAL
            try:
                outcome = query(target, host, qtype, tcp, rng.randrange(65536), min(1.2, finish - now))
            except TimeoutError:
                outcome = "TIMEOUT"
            except OSError:
                outcome = "IO_ERROR"
            except ValueError:
                outcome = "INVALID_RESPONSE"
            else:
                latency_sum += (time.monotonic() - sent) * 1000
            counts[outcome] += 1
    except KeyboardInterrupt:
        pass
    report("finish", started, counts, protocols, types, latency_sum)
    return 0 if counts["NOERROR_ANSWER"] else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--server", type=IPv4Address, default="192.168.138.10", help="private test resolver IPv4 (default: %(default)s)")
    parser.add_argument("--port", type=int, default=5334, help="test resolver port (default: %(default)s)")
    parser.add_argument("--duration", type=int, default=120, help="seconds to run, 1-1800 (default: %(default)s)")
    parser.add_argument("--clients", type=int, choices=range(1, 7), default=3, help="simulated browsing sessions (default: %(default)s)")
    parser.add_argument("--seed", type=int, default=42, help="random seed (default: %(default)s)")
    parser.add_argument("--local-fixture", action="store_true", help=f"use *.{SUFFIX} instead of public domains")
    args = parser.parse_args()
    if not any(args.server in network for network in LAB_NETWORKS):
        parser.error("--server must be a private or loopback IPv4 address")
    if not (1 <= args.port <= 65535 and 1 <= args.duration <= 1800):
        parser.error("--port must be 1-65535 and --duration must be 1-1800")
    return run((str(args.server), args.port), args.duration, args.clients, args.seed, args.local_fixture)


if __name__ == "__main__":
    raise SystemExit(main())
