#!/usr/bin/env python3
"""Exercise real Xray routing decisions through a local SOCKS5 inbound.

The test deliberately uses a Force Direct domain whose DNS answer belongs to
blocked-ipv4. It verifies the actual selected outbound, not just JSON validity.
"""
from __future__ import annotations

import json
import os
import queue
import tempfile
import socket
import signal
import ssl
import subprocess
import sys
import threading
import time
from typing import BinaryIO


def fail(message: str, process: subprocess.Popen[str] | None = None, logs: list[str] | None = None) -> None:
    print(f"FAIL: {message}", file=sys.stderr)
    if process is not None and process.poll() is not None:
        print(f"Xray exit code: {process.returncode}", file=sys.stderr)
    if logs:
        print("--- Xray log tail ---", file=sys.stderr)
        print("".join(logs[-100:]), file=sys.stderr)
    raise SystemExit(1)



def start_dns_servers() -> tuple[threading.Event, dict[str, int], threading.Lock, str, subprocess.Popen[bytes], tempfile.TemporaryDirectory[str], BinaryIO]:
    """Start deterministic local DNS-over-UDP and DNS-over-TCP responders."""
    stop = threading.Event()
    counts = {"udp": 0, "tcp": 0}
    lock = threading.Lock()

    def make_response(query: bytes) -> bytes:
        if len(query) < 17:
            return b""
        offset = 12
        while offset < len(query) and query[offset] != 0:
            offset += query[offset] + 1
        if offset + 5 > len(query):
            return b""
        qtype = int.from_bytes(query[offset + 1:offset + 3], "big")
        question = query[12:offset + 5]
        answers = 1 if qtype == 1 else 0
        header = query[:2] + b"\x81\x80" + query[4:6] + answers.to_bytes(2, "big") + b"\x00\x00\x00\x00"
        if not answers:
            return header + question
        answer = b"\xc0\x0c\x00\x01\x00\x01" + (60).to_bytes(4, "big") + b"\x00\x04" + socket.inet_aton("100.64.1.1")
        return header + question + answer

    def udp_worker() -> None:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as server:
            server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            server.bind(("127.0.0.1", 5353))
            server.settimeout(0.2)
            while not stop.is_set():
                try:
                    query, peer = server.recvfrom(4096)
                except socket.timeout:
                    continue
                with lock:
                    counts["udp"] += 1
                response = make_response(query)
                if response:
                    server.sendto(response, peer)

    def recv_exact(connection: socket.socket, size: int) -> bytes:
        result = bytearray()
        while len(result) < size:
            chunk = connection.recv(size - len(result))
            if not chunk:
                return b""
            result.extend(chunk)
        return bytes(result)

    def tcp_worker() -> None:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as server:
            server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            server.bind(("127.0.0.1", 5353))
            server.listen(8)
            server.settimeout(0.2)
            while not stop.is_set():
                try:
                    connection, _ = server.accept()
                except socket.timeout:
                    continue
                with connection:
                    connection.settimeout(2)
                    length = recv_exact(connection, 2)
                    if len(length) != 2:
                        continue
                    query = recv_exact(connection, int.from_bytes(length, "big"))
                    if not query:
                        continue
                    with lock:
                        counts["tcp"] += 1
                    response = make_response(query)
                    if response:
                        connection.sendall(len(response).to_bytes(2, "big") + response)

    cert_dir = tempfile.TemporaryDirectory(prefix="routeweaver-doh-")
    cert_path = os.path.join(cert_dir.name, "cert.pem")
    key_path = os.path.join(cert_dir.name, "key.pem")
    subprocess.run(
        [
            "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
            "-keyout", key_path, "-out", cert_path, "-days", "1",
            "-subj", "/CN=localhost",
            "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1",
            "-addext", "basicConstraints=critical,CA:TRUE",
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    doh_log = tempfile.TemporaryFile()
    doh_process = subprocess.Popen(
        ["go", "run", "./internal/xray/testdata/dohserver", cert_path, key_path],
        stdout=subprocess.DEVNULL,
        stderr=doh_log,
        start_new_session=True,
    )
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if doh_process.poll() is not None:
            doh_log.seek(0)
            output = doh_log.read().decode("utf-8", errors="replace")
            doh_log.close()
            cert_dir.cleanup()
            raise RuntimeError(f"local DoH fixture server exited during startup: {output[-2000:]}")
        try:
            with socket.create_connection(("127.0.0.1", 8443), timeout=0.2):
                break
        except OSError:
            time.sleep(0.1)
    else:
        try:
            os.killpg(doh_process.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            doh_process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(doh_process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            doh_process.wait(timeout=5)
        doh_log.close()
        cert_dir.cleanup()
        raise RuntimeError("local DoH fixture server did not become ready")

    threads = [
        threading.Thread(target=udp_worker, daemon=True),
        threading.Thread(target=tcp_worker, daemon=True),
    ]
    for thread in threads:
        thread.start()
    time.sleep(0.15)
    return stop, counts, lock, cert_path, doh_process, cert_dir, doh_log

def make_tls_client_hello(server_name: str) -> bytes:
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    incoming = ssl.MemoryBIO()
    outgoing = ssl.MemoryBIO()
    tls = context.wrap_bio(incoming, outgoing, server_side=False, server_hostname=server_name)
    try:
        tls.do_handshake()
    except ssl.SSLWantReadError:
        pass
    hello = outgoing.read()
    if not hello:
        raise RuntimeError("Python TLS stack did not produce a ClientHello")
    return hello



def main() -> None:
    if len(sys.argv) != 4:
        fail("usage: test_xray_routing.py <xray-binary> <config.json> <asset-dir>")
    binary, config, assets = sys.argv[1:]
    try:
        with open(config, "r", encoding="utf-8") as handle:
            generated = json.load(handle)
    except (OSError, json.JSONDecodeError) as error:
        fail(f"could not read generated Xray config: {error}")
    dns = generated.get("dns")
    rules = generated.get("routing", {}).get("rules", [])
    expected_dns_servers = {
        "127.0.0.1",
        "tcp://127.0.0.1:5353",
        "https://127.0.0.1:8443/dns-query",
    }
    actual_dns_servers = {server.get("address") for server in dns.get("servers", [])} if isinstance(dns, dict) else set()
    if not isinstance(dns, dict) or dns.get("tag") != "routeweaver-dns" or dns.get("disableFallback") is not True:
        fail("RouteWeaver-generated DNS tag or fail-closed setting is missing")
    if actual_dns_servers != expected_dns_servers:
        fail(f"RouteWeaver-generated DNS upstreams differ: {actual_dns_servers!r}")
    if not rules or rules[0].get("ruleTag") != "rw-dns-upstream" or rules[0].get("inboundTag") != ["routeweaver-dns"] or rules[0].get("outboundTag") != "direct-out":
        fail("RouteWeaver-generated DNS upstream routing rule is missing or selects the wrong outbound")
    print("PASS: runtime Xray config contains the RouteWeaver-generated DNS object and upstream routing rule")
    dns_stop, dns_counts, dns_lock, doh_cert, doh_process, doh_cert_dir, doh_log = start_dns_servers()
    env = os.environ.copy()
    env["XRAY_LOCATION_ASSET"] = assets
    env["SSL_CERT_FILE"] = doh_cert
    process = subprocess.Popen(
        [binary, "run", "-config", config],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        bufsize=1,
        env=env,
    )
    lines: queue.Queue[str] = queue.Queue()
    all_logs: list[str] = []

    def read_logs() -> None:
        assert process.stdout is not None
        for line in process.stdout:
            lines.put(line)

    threading.Thread(target=read_logs, daemon=True).start()

    def collect(seconds: float) -> list[str]:
        deadline = time.monotonic() + seconds
        fresh: list[str] = []
        while time.monotonic() < deadline:
            try:
                line = lines.get(timeout=max(0.01, deadline - time.monotonic()))
            except queue.Empty:
                break
            fresh.append(line)
            all_logs.append(line)
        return fresh

    try:
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            if process.poll() is not None:
                fail("Xray exited before SOCKS inbound became ready", process, all_logs)
            try:
                with socket.create_connection(("127.0.0.1", 10808), timeout=0.2):
                    break
            except OSError:
                collect(0.1)
        else:
            fail("Xray SOCKS inbound did not become ready", process, all_logs)

        cases = [
            ("deny.routeweaver.net", "block-out", "user BLOCK domain beats Force VPN"),
            ("198.51.100.10", "block-out", "user BLOCK IPv4"),
            ("2001:db8:ffff::1", "block-out", "user BLOCK IPv6 beats geographic IPv6"),
            ("router.local", "direct-out", "PRIVATE local domain beats Force VPN"),
            ("vpn.routeweaver.net", "vpn-out", "Force VPN domain"),
            ("direct.routeweaver.net", "direct-out", "Force Direct beats blocked-ipv4 after DNS"),
            ("geo.routeweaver.net", "vpn-out", "geographically blocked domain"),
            ("100.64.1.1", "vpn-out", "raw blocked-ipv4 destination"),
            ("2001:db8::1", "vpn-out", "raw blocked-ipv6 destination"),
            ("unmatched.routeweaver.net", "direct-out", "unknown destination defaults DIRECT"),
            ("dns-udp.routeweaver.net", "vpn-out", "IPOnDemand resolves through DNS over UDP"),
            ("dns-tcp.routeweaver.net", "vpn-out", "IPOnDemand resolves through DNS over TCP"),
            ("dns-doh.routeweaver.net", "vpn-out", "IPOnDemand resolves through DNS over HTTPS"),
        ]
        for destination, expected, description in cases:
            before = len(all_logs)
            try:
                with socket.create_connection(("127.0.0.1", 10808), timeout=2) as client:
                    client.settimeout(1.0)
                    client.sendall(b"\x05\x01\x00")
                    greeting = client.recv(2)
                    if greeting != b"\x05\x00":
                        fail(f"SOCKS greeting failed for {destination}: {greeting!r}", process, all_logs)
                    if ":" in destination:
                        address = b"\x04" + socket.inet_pton(socket.AF_INET6, destination)
                    elif destination.count(".") == 3 and all(part.isdigit() for part in destination.split(".")):
                        address = b"\x01" + socket.inet_aton(destination)
                    else:
                        encoded = destination.encode("ascii")
                        address = b"\x03" + bytes([len(encoded)]) + encoded
                    client.sendall(b"\x05\x01\x00" + address + b"\x00\x01")
                    try:
                        client.recv(10)
                    except (TimeoutError, OSError):
                        pass
            except OSError:
                # The test destinations are intentionally unroutable; route selection
                # is asserted from Xray's debug log before connection completion.
                pass
            fresh = collect(0.5)
            new_logs = all_logs[before:] + fresh
            marker = f"taking detour [{expected}]"
            if not any(marker in line for line in new_logs):
                fail(
                    f"{description}: expected outbound {expected!r} for {destination}, "
                    "but Xray did not log the expected detour",
                    process,
                    all_logs,
                )
            if expected == "vpn-out" and any("taking detour [direct-out]" in line and destination in line for line in new_logs):
                fail(
                    f"{description}: unavailable VPN must not fall back to DIRECT",
                    process,
                    all_logs,
                )
            print(f"PASS: {description} -> {expected}")

        with dns_lock:
            if dns_counts["udp"] < 1:
                fail("Xray did not query the configured DNS-over-UDP upstream", process, all_logs)
            if dns_counts["tcp"] < 1:
                fail("Xray did not query the configured DNS-over-TCP upstream", process, all_logs)
        print(f"PASS: Xray DNS upstream transports -> UDP={dns_counts['udp']} TCP={dns_counts['tcp']}")

        sniff_domain = "vpn.routeweaver.net"
        before = len(all_logs)
        client_hello = make_tls_client_hello(sniff_domain)
        with socket.create_connection(("127.0.0.1", 10809), timeout=2) as sniff_client:
            sniff_client.settimeout(1.0)
            sniff_client.sendall(client_hello)
            try:
                sniff_client.recv(1)
            except (TimeoutError, OSError):
                pass
        collect(0.5)
        sniff_logs = all_logs[before:]
        if not any(f"sniffed domain: {sniff_domain}" in line for line in sniff_logs):
            fail("Xray did not extract TLS SNI from the sniffing inbound", process, all_logs)
        if not any("taking detour [vpn-out]" in line and sniff_domain in line for line in sniff_logs):
            fail("TLS SNI did not select the Force VPN outbound", process, all_logs)
        if any("taking detour [direct-out]" in line and sniff_domain in line for line in sniff_logs):
            fail("TLS SNI Force VPN route unexpectedly fell back to DIRECT", process, all_logs)
        print("PASS: TLS SNI sniffing selects Force VPN without DIRECT fallback")

        before = len(all_logs)
        http_request = f"GET / HTTP/1.1\r\nHost: {sniff_domain}\r\nConnection: close\r\n\r\n".encode("ascii")
        with socket.create_connection(("127.0.0.1", 10809), timeout=2) as sniff_client:
            sniff_client.settimeout(1.0)
            sniff_client.sendall(http_request)
            try:
                sniff_client.recv(1)
            except (TimeoutError, OSError):
                pass
        collect(0.5)
        http_sniff_logs = all_logs[before:]
        if not any(f"sniffed domain: {sniff_domain}" in line for line in http_sniff_logs):
            fail("Xray did not extract HTTP Host from the sniffing inbound", process, all_logs)
        if not any("taking detour [vpn-out]" in line and sniff_domain in line for line in http_sniff_logs):
            fail("HTTP Host sniffing did not select the Force VPN outbound", process, all_logs)
        if any("taking detour [direct-out]" in line and sniff_domain in line for line in http_sniff_logs):
            fail("HTTP Host Force VPN route unexpectedly fell back to DIRECT", process, all_logs)
        print("PASS: HTTP Host sniffing selects Force VPN without DIRECT fallback")

        udp_cases = [
            ("direct.routeweaver.net", "direct-out", "UDP/443 Force Direct beats blocked-ipv4 after DNS"),
            ("geo.routeweaver.net", "vpn-out", "UDP/443 geographically blocked domain"),
            ("100.64.1.1", "vpn-out", "UDP/443 raw blocked-ipv4 destination"),
        ]
        for destination, expected, description in udp_cases:
            before = len(all_logs)
            with socket.create_connection(("127.0.0.1", 10808), timeout=2) as control:
                control.settimeout(1.0)
                control.sendall(b"\x05\x01\x00")
                if control.recv(2) != b"\x05\x00":
                    fail(f"SOCKS UDP greeting failed for {destination}", process, all_logs)
                control.sendall(b"\x05\x03\x00\x01\x00\x00\x00\x00\x00\x00")
                reply = control.recv(32)
                if len(reply) < 10 or reply[1] != 0:
                    fail(f"SOCKS UDP ASSOCIATE failed for {destination}: {reply!r}", process, all_logs)
                atyp = reply[3]
                if atyp == 1:
                    relay_host = socket.inet_ntop(socket.AF_INET, reply[4:8])
                    relay_port = int.from_bytes(reply[8:10], "big")
                elif atyp == 4:
                    relay_host = socket.inet_ntop(socket.AF_INET6, reply[4:20])
                    relay_port = int.from_bytes(reply[20:22], "big")
                elif atyp == 3:
                    length = reply[4]
                    relay_host = reply[5:5 + length].decode("ascii")
                    relay_port = int.from_bytes(reply[5 + length:7 + length], "big")
                else:
                    fail(f"Unsupported SOCKS UDP relay address type: {atyp}", process, all_logs)
                if relay_host in ("0.0.0.0", "::"):
                    relay_host = "127.0.0.1"
                if ":" in destination:
                    address = b"\x04" + socket.inet_pton(socket.AF_INET6, destination)
                elif destination.count(".") == 3 and all(part.isdigit() for part in destination.split(".")):
                    address = b"\x01" + socket.inet_aton(destination)
                else:
                    encoded = destination.encode("ascii")
                    address = b"\x03" + bytes([len(encoded)]) + encoded
                packet = b"\x00\x00\x00" + address + (443).to_bytes(2, "big") + b"routeweaver"
                with socket.socket(socket.AF_INET6 if ":" in relay_host else socket.AF_INET, socket.SOCK_DGRAM) as udp:
                    udp.settimeout(0.5)
                    udp.sendto(packet, (relay_host, relay_port))
                    try:
                        udp.recvfrom(2048)
                    except (TimeoutError, OSError):
                        pass
                collect(1.0)
            new_logs = all_logs[before:]
            marker = f"taking detour [{expected}]"
            if not any(marker in line and "udp:" in line.lower() for line in new_logs):
                fail(
                    f"{description}: expected UDP outbound {expected!r} for {destination}, "
                    "but Xray did not log the expected UDP detour",
                    process,
                    all_logs,
                )
            if expected == "vpn-out" and any("taking detour [direct-out]" in line and "udp:" in line.lower() and destination in line for line in new_logs):
                fail(
                    f"{description}: unavailable VPN must not fall back to DIRECT for UDP",
                    process,
                    all_logs,
                )
            print(f"PASS: {description} -> {expected}")
    finally:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)
        dns_stop.set()
        try:
            os.killpg(doh_process.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            doh_process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(doh_process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            doh_process.wait(timeout=5)
        doh_log.flush()
        doh_log.seek(0)
        doh_output = doh_log.read()
        doh_log.close()
        if b"ROUTEWEAVER_DOH_QUERY" not in doh_output:
            fail("Xray did not query the configured DNS-over-HTTPS upstream", process, all_logs)
        print("PASS: Xray queried the configured DNS-over-HTTPS upstream")
        doh_cert_dir.cleanup()


if __name__ == "__main__":
    main()
