import importlib.util
from pathlib import Path
import struct
import sys
import unittest


spec = importlib.util.spec_from_file_location(
    "audit_dns_filter_parity", Path(__file__).with_name("audit-dns-filter-parity.py"),
)
audit = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = audit
spec.loader.exec_module(audit)


NAME = "example.test"
QUESTION = audit.encode_name(NAME) + struct.pack("!2H", audit.A, 1)


def reply(answers=(), rcode=0):
    return audit.HEADER.pack(7, 0x8180 | rcode, 1, len(answers), 0, 0) + QUESTION + b"".join(answers)


def answer(payload, ttl=60):
    return audit.QUESTION_OWNER + audit.RR_HEADER.pack(audit.A, 1, ttl, len(payload)) + payload


class WireSamplesTest(unittest.TestCase):
    def test_ttl_and_record_order_are_preserved(self):
        first = b"\xc0\x00\x02\x01"
        second = b"\xc0\x00\x02\x02"
        baseline = audit.wire_signature(reply((answer(first), answer(second))))
        self.assertEqual(baseline["answer"], [
            [NAME, audit.A, 1, 60, "192.0.2.1"],
            [NAME, audit.A, 1, 60, "192.0.2.2"],
        ])
        self.assertNotEqual(baseline, audit.wire_signature(reply((answer(second), answer(first)))))
        self.assertNotEqual(baseline, audit.wire_signature(reply((answer(first, 30), answer(second)))))

    def test_cname_compression_does_not_change_the_signature(self):
        compressed = audit.rr(audit.QUESTION_OWNER, audit.CNAME, audit.QUESTION_OWNER)
        plain = audit.rr(audit.encode_name(NAME), audit.CNAME, audit.encode_name(NAME))
        self.assertEqual(audit.wire_signature(reply((compressed,))), audit.wire_signature(reply((plain,))))

    def test_semantic_and_exact_results_are_reported_independently(self):
        probe = audit.Probe("domain_a", NAME, audit.A, audit.BLOCK)
        empty, nxdomain = reply(), reply(rcode=3)
        self.assertEqual(audit.classify(empty, 7, probe), audit.BLOCK)
        self.assertEqual(audit.classify(nxdomain, 7, probe), audit.BLOCK)
        summary = audit.compare_wire_samples([probe], [0], {
            "adguard_home": {0: {"wire": audit.wire_signature(nxdomain)}},
            "lynxdns": {0: {"wire": audit.wire_signature(empty)}},
        })
        self.assertEqual(summary["different"], 1)
        self.assertEqual(summary["errors"], 0)
        self.assertEqual(summary["examples"][0]["adguard_home"]["wire"]["rcode"], 3)

    def test_sampling_is_repeatable_and_covers_both_ends(self):
        self.assertEqual(audit.wire_sample_indices(500, 3), (0, 249, 499))
        self.assertEqual(len(audit.wire_sample_indices(2, 100)), 2)
        self.assertEqual(len(audit.wire_sample_indices(500, 0)), 0)


if __name__ == "__main__":
    unittest.main()
