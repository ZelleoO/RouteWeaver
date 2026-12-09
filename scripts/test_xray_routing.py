#!/usr/bin/env python3
"""Exercise real Xray routing decisions through a local SOCKS5 inbound.

The test deliberately uses a Force Direct domain whose DNS answer belongs to
blocked-ipv4. It verifies the actual selected outbound, not just JSON validity.
"""
from __future__ import annotations

import os
import queue
import socket
import subprocess
import sys
import threading
import time


def fail(message: str, process: subprocess.Popen[str] | None = None, logs: list[str] | None = None) -> None:
    print(f"FAIL: {message}", file=sys.stderr)
    if process is not None and process.poll() is not None:
        print(f"Xray exit code: {process.returncode}", file=sys.stderr)
    if logs:
        print("--- Xray log tail ---", file=sys.stderr)
        print("".join(logs[-100:]), file=sys.stderr)
    raise SystemExit(1)


def main() -> None:
    if len(sys.argv) != 4:
        fail("usage: test_xray_routing.py <xray-binary> <config.json> <asset-dir>")
    binary, config, assets = sys.argv[1:]
    env = os.environ.copy()
    env["XRAY_LOCATION_ASSET"] = assets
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
            ("deny.routeweaver.net", "block-out", "user BLOCK domain"),
            ("router.local", "direct-out", "PRIVATE local domain"),
            ("vpn.routeweaver.net", "vpn-out", "Force VPN domain"),
            ("direct.routeweaver.net", "direct-out", "Force Direct beats blocked-ipv4 after DNS"),
            ("geo.routeweaver.net", "vpn-out", "geographically blocked domain"),
            ("100.64.1.1", "vpn-out", "raw blocked-ipv4 destination"),
            ("2001:db8::1", "vpn-out", "raw blocked-ipv6 destination"),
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
            print(f"PASS: {description} -> {expected}")
    finally:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)


if __name__ == "__main__":
    main()
