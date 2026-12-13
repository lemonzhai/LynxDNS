"""Compare advanced DNS rule decisions with a local AdGuard Home executable."""

import argparse
from contextlib import ExitStack
import hashlib
import importlib.util
import ipaddress
import json
from pathlib import Path
import socket
import socketserver
import struct
import sys
import tempfile

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("advanced_fixture", Path(__file__).with_name("audit-dns-filter-parity.py"))
dns = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = dns
spec.loader.exec_module(dns)

RULES = r"""
||loaded.example^
domain-only.example
0.0.0.0 hosts.example alias-hosts.example
192.0.2.10 office.example
192.0.2.11 office.example
2001:db8:1::20 office.example
||suffix.example^
@@||allowed.suffix.example^
||forced.allowed.suffix.example^$important
@@||vip.forced.allowed.suffix.example^$important
|literal.example|
||prefix-*.wild.example^
||*.adservice.example^
|start-
end.example|
||fragment
||old-anchor.example/*
/^re[0-9]{1,4}\.example$/
@@/^re88\.example$/
/^retyped[0-9]+\.example$/$dnstype=AAAA
||cancel.example^
||cancel.example^$badfilter
||cancel-type.example^$dnstype=A,important
||cancel-type.example^$badfilter,important,dnstype=A
||exception-cancel.example^
@@||exception-cancel.example^
@@||exception-cancel.example^$badfilter
||types.example^$dnstype=a|HTTPS
||except-type.example^$dnstype=~AAAA|~HTTPS
||single.example^$dnstype=~A|A
||excluded.example^$denyallow=keep.excluded.example|skip.excluded.example
||path.example^$client=127.0.0.0/8
||not-this-ip.example^$client=~127.0.0.1
||not-this-subnet.example^$client=~127.0.0.0/8
||by-name.example^$client='Office\, Test'
||not-this-name.example^$client=~'Office\, Test'
||by-tag.example^$ctag=device_pc|device_tv
||not-this-tag.example^$ctag=~device_pc
||tag-mix.example^$ctag=device_pc|~os_android
||mixed.example^$client=127.0.0.1,ctag=device_pc,dnstype=A
||other-client.example^$client=192.0.2.1
||other-tag.example^$ctag=device_phone
$dnstype=CAA,denyallow=keep-caa.example,dnsrewrite=NOERROR;;
||ip.example^$dnsrewrite=192.0.2.55
||v6.example^$dnsrewrite=2001:db8::55
||expanded.example^$dnsrewrite=NOERROR;A;192.0.2.56
||expanded-v6.example^$dnsrewrite=NOERROR;AAAA;2001:db8::56
||alias.example^$dnsrewrite=target.example
||alias-full.example^$dnsrewrite=NOERROR;CNAME;target.example
||negative.example^$dnsrewrite=NXDOMAIN
||refuse.example^$dnsrewrite=REFUSED;;
||failure.example^$dnsrewrite=SERVFAIL
||empty.example^$dnsrewrite=NOERROR;;
||text.example^$dnsrewrite=NOERROR;TXT;sample\,value
||mail.example^$dnsrewrite=NOERROR;MX;5 mailhost.example
||service.example^$dnsrewrite=NOERROR;SRV;5 10 443 host.example
||secure.example^$dnsrewrite=NOERROR;HTTPS;1 . alpn=h3
||binding.example^$dnsrewrite=NOERROR;SVCB;2 host.example alpn=h2
||5.2.0.192.in-addr.arpa^$dnsrewrite=NOERROR;PTR;host.example.
||multi.example^$dnsrewrite=192.0.2.80
||multi.example^$dnsrewrite=192.0.2.81
@@||multi.example^$dnsrewrite=192.0.2.81
||skip-all.example^$dnsrewrite=192.0.2.80
@@||skip-all.example^$dnsrewrite
||strong.example^$important,dnsrewrite=192.0.2.99
@@||strong.example^$dnsrewrite
||specific.example^$dnsrewrite=192.0.2.99,important
@@||specific.example^$dnsrewrite=192.0.2.99
||equal.example^$important,dnsrewrite=192.0.2.99
@@||equal.example^$important,dnsrewrite
||both.example^$dnsrewrite=192.0.2.98
||both.example^$important,dnsrewrite=192.0.2.99
@@||both.example^$dnsrewrite
||response-target.example^$dnstype=CNAME
||pass-target.example^$dnstype=~CNAME
||192.0.2.88^$dnstype=A
||2001:db8::88^$dnstype=AAAA
||192.0.2.89^$dnstype=HTTPS
||203.0.113.1^
@@||203.0.113.1^
||192.0.2.90^
||ads.example^
@@||allowed.ads.example^
||deny.example^$denyallow=exempt.deny.example
||host-conflict.example^
192.0.2.222 child.host-conflict.example
||imp-host.example^$important
192.0.2.223 imp-host.example
||rewrite-allow.example^$dnsrewrite=192.0.2.87
@@||rewrite-allow.example^
||rewrite-empty-exception.example^$dnsrewrite=192.0.2.88
@@||rewrite-empty-exception.example^$dnsrewrite=NOERROR;;
||rewrite-negative.example^$dnsrewrite=REFUSED,important
@@||rewrite-negative.example^$dnsrewrite=REFUSED
||opposite.example^$dnsrewrite=192.0.2.80
@@||opposite.example^$dnsrewrite=192.0.2.82
||rewrite-alias.example^$dnsrewrite=target.example,important
@@||rewrite-alias.example^$dnsrewrite=target.example
||negate-type.example^$dnstype=AAAA
||negate-type.example^$badfilter,dnstype=A
||zh.*.example^
||ad-*.mask.example^$denyallow=ad-static.mask.example
||part^
||wrongtag.example^$ctag=~device_phone
||wrongname.example^$client=~'Office Two'
||combo.example^$ctag=device_pc|~device_pc
||chain-type.example^$dnstype=CNAME
||type-list.example^$dnstype=~AAAA|~HTTPS|~CNAME
@@||special.ads.example^$dnstype=HTTPS
||important.ads.example^$dnstype=A,important
@@||important.ads.example^$dnstype=A
||escaped.example^$client="Office\, Test"
||skip-client.example^$client=~127.0.0.0/24|127.0.0.1
||switch.example^$dnstype=~A|AAAA
||redirect-loop.example^$dnsrewrite=redirect-loop.example
||terminal-cname.example^$dnsrewrite=target.example
||terminal-cname.example^$dnsrewrite=REFUSED,important
||terminal-rcode.example^$dnsrewrite=NXDOMAIN
||terminal-rcode.example^$dnsrewrite=target.example
||self-first.example^$dnsrewrite=self-first.example
||self-first.example^$dnsrewrite=192.0.2.7
||self-last.example^$dnsrewrite=192.0.2.7
||self-last.example^$dnsrewrite=self-last.example
||absolute-alias.example^$dnsrewrite=NOERROR;CNAME;target.example.
||mapped-client.example^$client=::ffff:127.0.0.1/128
||except-mapped.example^$client=~::ffff:127.0.0.1
||not-dotted.example^
@@||not-dotted.example.^
dotted-mask.example.
bare-first.example
192.0.2.71 bare-first.example
192.0.2.72 bare-last.example
bare-last.example
||rewrite-zero.example^$dnsrewrite=0.0.0.0
||mixed-ports.example^$dnsrewrite=NOERROR;HTTPS;1 . alpn=h2 port=8443
||regex-cancel.example^
@@/^regex-cancel[.]example$/
@@/^regex-cancel[.]example$/$badfilter
||go.ads.example^$important
@@||go.ads.example^$important
||go.ads.example^$badfilter,important
||typed-alias.example^$dnstype=AAAA,dnsrewrite=2001:db8::3
||foo--*.example^$ctag=device_pc
||cross.example^$important
@@||cross.example^$client=127.0.0.1
||www.intl.example^$dnstype=AAAA
||xn--fsqu00a.example^
||ad22.glob.example^
@@||ad*.glob.example^$client=127.0.0.1
||before-*.anchor.example|
||*.element.example^
||*^$dnstype=NAPTR,denyallow=permit-naptr.example
""".strip()
RULES += "\n/^(long-match|" + "|".join(f"other-{i}" for i in range(70)) + r")\.example$/"

DIRECT = """
loaded.example domain-only.example a.domain-only.example hosts.example alias-hosts.example hostsalias-hosts.example
office.example sub.office.example suffix.example sub.suffix.example xallowed.suffix.example
allowed.suffix.example forced.allowed.suffix.example vip.forced.allowed.suffix.example suffix.example.org
literal.example sub.literal.example prefix-42.wild.example a.adservice.example adservice.example
start-example.example sub.start-example.example the-end.example end.example.org a.fragment.example
xfragment.example old-anchor.example re123.example re88.example retyped9.example cancel.example cancel-type.example
exception-cancel.example types.example except-type.example single.example excluded.example keep.excluded.example
sub.keep.excluded.example skip.excluded.example path.example not-this-ip.example not-this-subnet.example
by-name.example not-this-name.example by-tag.example not-this-tag.example tag-mix.example mixed.example
other-client.example other-tag.example ip.example v6.example expanded.example expanded-v6.example
alias.example alias-full.example negative.example refuse.example failure.example empty.example multi.example
skip-all.example strong.example specific.example equal.example both.example response-target.example
pass-target.example ads.example allowed.ads.example ordinary.example
exempt.deny.example other.deny.example child.host-conflict.example imp-host.example rewrite-allow.example
rewrite-empty-exception.example rewrite-negative.example opposite.example rewrite-alias.example negate-type.example
zh.ad.example ad-static.mask.example ad-news.mask.example part example.part xpart part.example
wrongtag.example wrongname.example combo.example type-list.example special.ads.example important.ads.example
escaped.example skip-client.example switch.example redirect-loop.example rewrite-zero.example
mixed-ports.example regex-cancel.example go.ads.example typed-alias.example foo--a.example cross.example
www.intl.example b.xn--fsqu00a.example ad22.glob.example before-ads.anchor.example
child.before-ads.anchor.example deep.ad.element.example long-match.example
terminal-cname.example terminal-rcode.example self-first.example self-last.example absolute-alias.example
mapped-client.example except-mapped.example not-dotted.example sub.not-dotted.example
dotted-mask.example dotted-mask.example.org sub.dotted-mask.example.net bare-first.example bare-last.example
""".split()
SPECIAL = {
    "mail.example": 15, "text.example": 16, "service.example": 33, "secure.example": 65,
    "binding.example": 64, "5.2.0.192.in-addr.arpa": 12, "probe-caa.example": 257, "keep-caa.example": 257,
    "address.example": 1, "address-v6.example": 28, "hint.example": 65, "allowed-address.example": 1,
    "alias-response.example": 1, "alias-pass.example": 1, "chain.example": 1, "address-chain.example": 1,
    "reject-naptr.example": 35, "permit-naptr.example": 35,
}


def configure_upstream(server):
    owner = dns.QUESTION_OWNER
    payloads = {**dns.BASE_ANSWERS, 257: b"\x00\x05issueexample.org", 16: b"\x05local", 35: bytes(8)}
    server.default_replies = {kind: (1, dns.rr(owner, kind, data)) for kind, data in payloads.items()}
    server.overrides = {}
    for name, target, ip in [
        ("alias-response.example", "response-target.example", "192.0.2.42"),
        ("alias-pass.example", "pass-target.example", "192.0.2.42"),
        ("chain.example", "a.ads.example", "192.0.2.42"),
        ("address-chain.example", "host.example", "192.0.2.90"),
    ]:
        encoded = dns.encode_name(target)
        server.overrides[name, dns.A] = (
            2, dns.rr(owner, dns.CNAME, encoded) + dns.rr(encoded, dns.A, socket.inet_aton(ip)),
        )
    for name, ip in [("address.example", "192.0.2.88"), ("address-v6.example", "2001:db8::88"),
                     ("allowed-address.example", "203.0.113.1")]:
        kind = SPECIAL[name]
        server.overrides[name, kind] = 1, dns.rr(owner, kind, ipaddress.ip_address(ip).packed)
    hint = b"\x00\x01\x00" + struct.pack("!HH", 4, 4) + socket.inet_aton("192.0.2.89")
    server.overrides["hint.example", dns.HTTPS] = 1, dns.rr(owner, dns.HTTPS, hint)


def decision(sock, site, kind, tx):
    probe = dns.Probe("advanced", site, kind, dns.OK)
    reply, error = dns.exchange(sock, probe, tx)
    if error:
        raise RuntimeError(error)
    ident, flags, questions, answers, _, _ = dns.HEADER.unpack_from(reply)
    name, offset = dns.read_name(reply, dns.HEADER.size)
    if ident != tx or not flags & 0x8000 or flags & 0x0200 or questions != 1 or name.lower() != site:
        raise RuntimeError(f"invalid response for {site}/{kind}")
    if struct.unpack_from("!2H", reply, offset) != (kind, 1):
        raise RuntimeError(f"question changed for {site}/{kind}")
    if flags & 15:
        return {"rcode": flags & 15}
    offset += 4
    records = []
    for _ in range(answers):
        owner, offset = dns.read_name(reply, offset)
        rrtype, rrclass, _, length = dns.RR_HEADER.unpack_from(reply, offset)
        start = offset + dns.RR_HEADER.size
        offset = start + length
        if rrtype in (15, 33):
            numbers = "!H" if rrtype == 15 else "!3H"
            target = dns.read_name(reply, start + struct.calcsize(numbers))[0]
            data = [*struct.unpack_from(numbers, reply, start), target.lower()]
        else:
            data = dns.wire_rdata(reply, rrtype, start, offset)
        records.append([owner.lower(), rrtype, rrclass, data])
    # The two default blocking modes use an empty answer and a zero IP.
    if not records or all(rr[1] in (1, 28) and rr[3] in ("0.0.0.0", "::") for rr in records):
        return "blocked_or_empty"
    return records


def run_engine(stack, binary, mode, server, rule_url, witness_url, cases):
    work = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="lynx-advanced-")))
    web, port, native = dns.choose_ports()
    reference = mode == "adguard_home"
    client = {"name": "Office, Test", "tags": ["device_pc"]}

    def configure(settings):
        if reference:
            settings["filtering"]["blocking_mode"] = "default"
            settings["clients"] = {"persistent": [{**client, "ids": [dns.LOOPBACK], "use_global_settings": True}]}
            return
        settings["advanced"]["filter_clients"] = [{**client, "addresses": [dns.LOOPBACK]}]
        if mode == "builtin":
            settings["geo"]["ad_filter_url"] = rule_url
            (work / "geo").mkdir()
            (work / "geo/ad-filter.txt").write_text(RULES, encoding="utf-8")
        elif mode == "custom":
            (work / "filter-lists").mkdir()
            (work / "filter-lists/custom-rules.txt").write_text(RULES, encoding="utf-8")

    version, _, _, process = dns.start_engine(
        stack, work, str(binary.resolve()), "adguard_home" if reference else "lynxdns", web, port, native,
        f"{dns.LOOPBACK}:{server.server_address[1]}", witness_url if mode in ("builtin", "custom") else rule_url,
        cacheless=True, configure=configure,
    )
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.connect((dns.LOOPBACK, port))
        dns.poll_ready(lambda: decision(sock, "loaded.example", dns.A, 3) == "blocked_or_empty", mode, process)
        observed = {f"{name}/{kind}": decision(sock, name, kind, index+10) for index, (name, kind) in enumerate(cases)}
    return {"version": version, "observed": observed}


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--lynxdns", required=True, type=Path)
    cli.add_argument("--adguardhome", required=True, type=Path)
    cli.add_argument("--report", required=True, type=Path)
    args = cli.parse_args()
    cases = list(dict.fromkeys([(name, kind) for name in DIRECT for kind in (dns.A, dns.AAAA, dns.HTTPS)] + list(SPECIAL.items())))
    report = {"cases_per_engine": len(cases), "rules_sha256": hashlib.sha256(RULES.encode()).hexdigest(),
              "engines": {}, "passed": False}
    with ExitStack() as stack:
        server = stack.enter_context(socketserver.UDPServer((dns.LOOPBACK, 0), dns.FixtureDNS))
        configure_upstream(server)
        dns.run_server(stack, server)

        def listing(text):
            source = stack.enter_context(dns.ThreadingHTTPServer((dns.LOOPBACK, 0), dns.FixtureHTTP))
            source.data = text.encode()
            dns.run_server(stack, source)
            return f"http://{dns.LOOPBACK}:{source.server_port}/list.txt"

        rule_url, witness_url = listing(RULES), listing("||readiness.invalid^")
        for mode in ("adguard_home", "subscription", "builtin", "custom"):
            binary = args.adguardhome if mode == "adguard_home" else args.lynxdns
            with binary.open("rb") as stream:
                digest = hashlib.file_digest(stream, "sha256").hexdigest()
            try:
                with ExitStack() as run:
                    result = run_engine(run, binary, mode, server, rule_url, witness_url, cases)
            except (RuntimeError, OSError, ValueError, struct.error) as err:
                # A rejected custom rules file can leave the DNS process up
                # without any active rules. Keep evidence from earlier modes.
                report["engines"][mode] = {"binary_sha256": digest, "error": str(err)}
                args.report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
                print(mode, "failed:", err, file=sys.stderr)
                return 1
            result["binary_sha256"] = digest
            report["engines"][mode] = result
            reference = report["engines"]["adguard_home"]["observed"]
            differences = [key for key, value in result["observed"].items() if reference[key] != value]
            result["differences"] = differences
            print(mode, "cases", len(cases), "differences", len(differences), differences[:20], flush=True)
    report["passed"] = not any(row["differences"] for row in report["engines"].values())
    args.report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    return 0 if report["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
