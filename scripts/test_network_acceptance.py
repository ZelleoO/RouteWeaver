#!/usr/bin/env python3
"""Deterministic logic tests for the manual external network acceptance script."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[1]
SCRIPT = REPO_ROOT / "scripts" / "network_acceptance.sh"

FAKE_CURL = r'''#!/usr/bin/env python3
import os
from pathlib import Path
import sys

args = sys.argv[1:]
if args[:2] == ["--help", "all"]:
    print("--doh-url")
    raise SystemExit(0)
if args == ["--version"]:
    print("curl 8.10.0 HTTP3")
    raise SystemExit(0)
if "--connect-timeout" not in args or "--max-time" not in args:
    raise SystemExit("curl timeout options are missing")
if "--noproxy" not in args or args[args.index("--noproxy") + 1] != "*":
    raise SystemExit("curl must bypass environment proxies for datapath acceptance")

if os.environ.get("FAKE_VPN_URL") and os.environ["FAKE_VPN_URL"] in args:
    if "--ipv4" not in args or "--ipv6" in args:
        raise SystemExit("IPv4 VPN outage probe must explicitly force IPv4")
    raise SystemExit(int(os.environ.get("FAKE_VPN_EXIT", "7")))
if os.environ.get("FAKE_VPN_IPV6_URL") and os.environ["FAKE_VPN_IPV6_URL"] in args:
    if "--ipv6" not in args or "--ipv4" in args:
        raise SystemExit("IPv6 VPN outage probe must explicitly force IPv6")
    raise SystemExit(int(os.environ.get("FAKE_VPN_IPV6_EXIT", "7")))
if "--http3-only" in args or "--doh-url" in args or "https://api.ipify.org" in args:
    if "--ipv4" not in args:
        raise SystemExit("IPv4 acceptance probe must explicitly force IPv4")
if "--ipv6" in args and "--ipv4" in args:
    raise SystemExit("IPv6 acceptance probe cannot force IPv4")
if "--doh-url" in args:
    print(os.environ.get("FAKE_DOH_IP", "198.51.100.10"))
    raise SystemExit(int(os.environ.get("FAKE_DOH_EXIT", "0")))
if "--http3-only" in args:
    output_path = args[args.index("--output") + 1]
    Path(output_path).write_text("ip=" + os.environ.get("FAKE_QUIC_IP", "198.51.100.10") + "\n", encoding="utf-8")
    print(os.environ.get("FAKE_QUIC_HTTP_VERSION", "3"))
    raise SystemExit(int(os.environ.get("FAKE_QUIC_EXIT", "0")))
if "--ipv6" in args:
    print(os.environ.get("FAKE_IPV6_IP", "2001:db8::10"))
    raise SystemExit(int(os.environ.get("FAKE_IPV6_EXIT", "0")))
if "https://api.ipify.org" in args:
    print(os.environ.get("FAKE_HTTPS_IP", "198.51.100.10"))
    raise SystemExit(int(os.environ.get("FAKE_HTTPS_EXIT", "0")))
raise SystemExit("unexpected fake curl arguments: " + repr(args))
'''

FAKE_DIG = r'''#!/usr/bin/env python3
import os
import sys

args = sys.argv[1:]
if "-6" in args:
    value = os.environ.get("FAKE_DNS_IPV6", "2001:db8::10")
elif "-4" not in args:
    raise SystemExit("IPv4 DNS acceptance probe must explicitly force IPv4")
elif "+tcp" in args:
    value = os.environ.get("FAKE_DNS_TCP_IP", "198.51.100.10")
else:
    value = os.environ.get("FAKE_DNS_UDP_IP", "198.51.100.10")
print('"' + value + '"')
'''


class NetworkAcceptanceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        for name, body in (("curl", FAKE_CURL), ("dig", FAKE_DIG)):
            path = self.bin / name
            path.write_text(body, encoding="utf-8")
            path.chmod(0o755)
        self.env = os.environ.copy()
        self.env.update({
            "PATH": str(self.bin) + os.pathsep + os.environ.get("PATH", ""),
            "HTTP_PROXY": "http://127.0.0.1:9",
            "HTTPS_PROXY": "http://127.0.0.1:9",
            "ALL_PROXY": "http://127.0.0.1:9",
            "EXPECTED_EGRESS_IPV4": "198.51.100.10",
            "EXPECTED_DNS_EGRESS_IPV4": "198.51.100.10",
            "EXPECTED_DOH_EGRESS_IPV4": "198.51.100.10",
            "EXPECTED_QUIC_EGRESS_IPV4": "198.51.100.10",
            "FAKE_HTTPS_IP": "198.51.100.10",
            "FAKE_DNS_UDP_IP": "198.51.100.10",
            "FAKE_DNS_TCP_IP": "198.51.100.10",
            "FAKE_DOH_IP": "198.51.100.10",
            "FAKE_QUIC_IP": "198.51.100.10",
        })

    def tearDown(self):
        self.temp.cleanup()

    def run_script(self, **overrides):
        env = self.env.copy()
        env.update({key: str(value) for key, value in overrides.items()})
        return subprocess.run(
            ["bash", str(SCRIPT)],
            cwd=REPO_ROOT,
            env=env,
            text=True,
            capture_output=True,
            check=False,
        )

    def assert_rejected(self, result, message):
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn(message, result.stderr)

    def test_accepts_matching_https_dns_doh_quic_and_ipv6(self):
        result = self.run_script(
            EXPECTED_EGRESS_IPV6="2001:db8::10",
            EXPECTED_DNS_EGRESS_IPV6="2001:db8::10",
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("PASS: HTTPS, DNS source IP and QUIC/HTTP3 egress match", result.stdout)

    def test_rejects_https_egress_mismatch(self):
        result = self.run_script(FAKE_HTTPS_IP="203.0.113.20")
        self.assert_rejected(result, "HTTPS egress does not match")

    def test_rejects_dns_udp_source_mismatch(self):
        result = self.run_script(FAKE_DNS_UDP_IP="203.0.113.20")
        self.assert_rejected(result, "DNS UDP/TCP source does not match")

    def test_rejects_dns_tcp_source_mismatch(self):
        result = self.run_script(FAKE_DNS_TCP_IP="203.0.113.20")
        self.assert_rejected(result, "DNS UDP/TCP source does not match")

    def test_rejects_doh_egress_mismatch(self):
        result = self.run_script(FAKE_DOH_IP="203.0.113.20")
        self.assert_rejected(result, "DoH-resolved HTTPS egress does not match")

    def test_rejects_non_http3_quic_negotiation(self):
        result = self.run_script(FAKE_QUIC_HTTP_VERSION="2")
        self.assert_rejected(result, "expected HTTP/3")

    def test_rejects_quic_egress_mismatch(self):
        result = self.run_script(FAKE_QUIC_IP="203.0.113.20")
        self.assert_rejected(result, "QUIC egress does not match")

    def test_rejects_invalid_probe_timeout(self):
        for value in ("0", "121", "not-a-number"):
            with self.subTest(value=value):
                result = self.run_script(NETWORK_PROBE_TIMEOUT_SECONDS=value)
                self.assert_rejected(result, "NETWORK_PROBE_TIMEOUT_SECONDS must be an integer")

    def test_accepts_maximum_probe_timeout(self):
        result = self.run_script(NETWORK_PROBE_TIMEOUT_SECONDS="120")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_accepts_vpn_outage_connection_refused_or_timeout(self):
        for exit_code in (7, 28):
            with self.subTest(exit_code=exit_code):
                result = self.run_script(
                    VPN_OUTAGE_PROBE_URL="https://force-vpn.example.net/health",
                    VPN_OUTAGE_TIMEOUT_SECONDS="10",
                    FAKE_VPN_URL="https://force-vpn.example.net/health",
                    FAKE_VPN_EXIT=exit_code,
                )
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn("PASS: Force-VPN destination connection failed", result.stdout)

    def test_accepts_ipv6_vpn_outage_connection_refused_or_timeout(self):
        for exit_code in (7, 28):
            with self.subTest(exit_code=exit_code):
                result = self.run_script(
                    VPN_OUTAGE_PROBE_URL_IPV6="https://force-vpn-v6.example.net/health",
                    VPN_OUTAGE_TIMEOUT_SECONDS="10",
                    FAKE_VPN_IPV6_URL="https://force-vpn-v6.example.net/health",
                    FAKE_VPN_IPV6_EXIT=exit_code,
                )
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn("PASS: Force-VPN destination connection failed over IPv6", result.stdout)

    def test_rejects_ipv6_vpn_outage_probe_that_still_connects(self):
        result = self.run_script(
            VPN_OUTAGE_PROBE_URL_IPV6="https://force-vpn-v6.example.net/health",
            FAKE_VPN_IPV6_URL="https://force-vpn-v6.example.net/health",
            FAKE_VPN_IPV6_EXIT="0",
        )
        self.assert_rejected(result, "Force-VPN destination remained reachable over IPv6")

    def test_rejects_non_https_ipv6_vpn_outage_probe(self):
        result = self.run_script(VPN_OUTAGE_PROBE_URL_IPV6="http://force-vpn-v6.example.net/health")
        self.assert_rejected(result, "VPN_OUTAGE_PROBE_URL for IPv6 must use HTTPS")

    def test_rejects_vpn_outage_probe_that_still_connects(self):
        result = self.run_script(
            VPN_OUTAGE_PROBE_URL="https://force-vpn.example.net/health",
            FAKE_VPN_URL="https://force-vpn.example.net/health",
            FAKE_VPN_EXIT="0",
        )
        self.assert_rejected(result, "Force-VPN destination remained reachable")

    def test_rejects_inconclusive_vpn_outage_probe(self):
        result = self.run_script(
            VPN_OUTAGE_PROBE_URL="https://force-vpn.example.net/health",
            FAKE_VPN_URL="https://force-vpn.example.net/health",
            FAKE_VPN_EXIT="6",
        )
        self.assert_rejected(result, "VPN outage probe was inconclusive")

    def test_rejects_ipv6_egress_mismatch(self):
        result = self.run_script(
            EXPECTED_EGRESS_IPV6="2001:db8::10",
            FAKE_IPV6_IP="2001:db8::20",
        )
        self.assert_rejected(result, "IPv6 egress mismatch")

    def test_rejects_ipv6_dns_source_mismatch(self):
        result = self.run_script(
            EXPECTED_DNS_EGRESS_IPV6="2001:db8::10",
            FAKE_DNS_IPV6="2001:db8::20",
        )
        self.assert_rejected(result, "DNS IPv6 source mismatch")


if __name__ == "__main__":
    unittest.main(verbosity=2)
