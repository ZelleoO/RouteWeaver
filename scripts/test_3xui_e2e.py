#!/usr/bin/env python3
"""Isolated E2E against the pinned 3x-ui panel and its real running Xray router.

All services are local to the ephemeral CI runner. No production panel or
external destination traffic is used. API credentials are kept out of output.
"""
from __future__ import annotations

import hashlib
import json
import os
import pathlib
import ssl
import subprocess
import sys
import time
import urllib.parse
import urllib.request


BASE_URL = os.environ.get("ROUTEWEAVER_3XUI_E2E_URL", "https://localhost:2053")
TOKEN = os.environ["ROUTEWEAVER_3XUI_TOKEN"]
ROUTEWEAVER = pathlib.Path(os.environ["ROUTEWEAVER_BIN"])
DATA_ROOT = pathlib.Path(os.environ["ROUTEWEAVER_DATA_ROOT"])
XRAY_BINARY = pathlib.Path(os.environ["XRAY_BINARY"])
XUI_BINARY = pathlib.Path(os.environ["XUI_BINARY"])
PANEL_LOG = pathlib.Path(os.environ.get("XUI_E2E_LOG", "/tmp/3x-ui-e2e.log"))
BACKUP = pathlib.Path(os.environ.get("ROUTEWEAVER_E2E_BACKUP", "/tmp/3x-ui-e2e-backup.json"))
PREVIEW = pathlib.Path("/tmp/routeweaver-3xui-e2e-preview.json")
SSL = ssl.create_default_context()
PROCESS: subprocess.Popen[str] | None = None
ORIGINAL: tuple[dict, str] | None = None


def request(method: str, route: str, form: dict[str, str] | None = None):
    data = urllib.parse.urlencode(form).encode() if form is not None else None
    req = urllib.request.Request(
        BASE_URL.rstrip("/") + route,
        data=data,
        method=method,
        headers={
            "Accept": "application/json",
            "Authorization": "Bearer " + TOKEN,
            **({"Content-Type": "application/x-www-form-urlencoded"} if data is not None else {}),
        },
    )
    with urllib.request.urlopen(req, context=SSL, timeout=10) as response:
        payload = json.loads(response.read())
    if not payload.get("success"):
        raise RuntimeError("3x-ui API rejected an isolated E2E request")
    return payload.get("obj")


def get_template() -> tuple[dict, str]:
    obj = request("POST", "/panel/api/xray/")
    if isinstance(obj, str):
        obj = json.loads(obj)
    raw = obj.get("xraySetting")
    if isinstance(raw, str):
        raw = json.loads(raw)
    if not isinstance(raw, dict):
        raise RuntimeError("3x-ui returned an invalid Xray template")
    return raw, str(obj.get("outboundTestUrl") or "")


def update_template(config: dict, test_url: str):
    request("POST", "/panel/api/xray/update", {
        "xraySetting": json.dumps(config, separators=(",", ":")),
        "outboundTestUrl": test_url,
    })


def wait_for_panel():
    deadline = time.monotonic() + 90
    last_error = None
    while time.monotonic() < deadline:
        if PROCESS is not None and PROCESS.poll() is not None:
            raise RuntimeError(f"3x-ui exited during startup (code {PROCESS.returncode})")
        try:
            request("POST", "/panel/api/xray/")
            status = request("GET", "/panel/api/server/status")
            if status and status.get("xray", {}).get("state") == "running":
                return
        except Exception as exc:  # startup is asynchronous
            last_error = exc
        time.sleep(2)
    raise RuntimeError(f"3x-ui did not become ready; last API error: {type(last_error).__name__ if last_error else 'none'}")


def prepare_compatible_test_template():
    config, test_url = get_template()
    routing = config.setdefault("routing", {})
    rules = routing.get("rules") or []
    api_rules = [
        rule for rule in rules
        if rule.get("outboundTag") == "api"
        and "api" in (rule.get("inboundTag") if isinstance(rule.get("inboundTag"), list)
                      else [rule.get("inboundTag")])
    ]
    if len(api_rules) != 1:
        raise RuntimeError("pinned stock panel template did not contain exactly one internal API rule")

    # Keep the panel's stock geosite.dat/geoip.dat untouched. The RouteWeaver
    # apply path must install its own content-addressed ext resources alongside
    # those files and prove that the panel can resolve them through its API.

    # This is a disposable panel. The test deliberately performs the manual
    # migration described in docs/three-x-ui-migration.md: retain API routing,
    # remove stock rules/finalRules only after recording the original template,
    # then add isolated, non-networking route targets.
    config["routing"]["rules"] = [api_rules[0]]
    config["routing"]["domainStrategy"] = "IPOnDemand"
    outbounds = config.get("outbounds") or []
    direct = next((item for item in outbounds if item.get("tag") == "direct"), None)
    if direct is None:
        raise RuntimeError("stock panel template has no direct outbound")
    settings = direct.setdefault("settings", {})
    settings.pop("finalRules", None)

    present = {item.get("tag") for item in outbounds}
    additions = [
        {"tag": "direct-out", "protocol": "freedom", "settings": {}},
        {"tag": "vpn-out", "protocol": "blackhole", "settings": {}},
        {"tag": "block-out", "protocol": "blackhole", "settings": {}},
    ]
    for item in additions:
        if item["tag"] not in present:
            outbounds.append(item)
    config["outbounds"] = outbounds
    update_template(config, test_url)

    saved, _ = get_template()
    if saved != config:
        raise RuntimeError("3x-ui save path transformed the compatibility test template")
    status = request("GET", "/panel/api/server/status")
    if status.get("xray", {}).get("state") != "running":
        raise RuntimeError("Xray did not remain running after the compatibility template update")
    return test_url


def run_cli(*args: str):
    env = os.environ.copy()
    env["ROUTEWEAVER_3XUI_TOKEN"] = TOKEN
    result = subprocess.run(
        [str(ROUTEWEAVER), *args],
        env=env,
        text=True,
        capture_output=True,
        timeout=120,
    )
    if result.returncode:
        # CLI output is safe by contract; never print API token or full config.
        raise RuntimeError(
            f"RouteWeaver command failed ({args[0]}): "
            f"{result.stderr.strip() or result.stdout.strip()}"
        )
    return result.stdout.strip()


def run_cli_expect_failure(*args: str):
    env = os.environ.copy()
    env["ROUTEWEAVER_3XUI_TOKEN"] = TOKEN
    result = subprocess.run(
        [str(ROUTEWEAVER), *args],
        env=env,
        text=True,
        capture_output=True,
        timeout=120,
    )
    if result.returncode == 0:
        raise RuntimeError(f"RouteWeaver command unexpectedly succeeded ({args[0]})")
    return result.stderr.strip() or result.stdout.strip()


def route_test_snapshot(domain: str) -> dict:
    obj = request("POST", "/panel/api/xray/routeTest", {
        "inboundTag": "",
        "domain": domain,
        "ip": "",
        "port": "443",
        "network": "tcp",
        "protocol": "",
        "email": "",
    })
    if isinstance(obj, str):
        obj = json.loads(obj)
    if not isinstance(obj, dict) or not isinstance(obj.get("matched"), bool):
        raise RuntimeError("3x-ui returned an invalid route baseline")
    return {
        "matched": obj["matched"],
        "outboundTag": obj.get("outboundTag") or "",
        "groupTags": obj.get("groupTags") or [],
    }


def verify_rollback_baseline(expected_template: tuple[dict, str], expected_route: dict):
    observed_template = get_template()
    if observed_template != expected_template:
        raise RuntimeError("3x-ui template differs from the pre-apply backup after rollback")
    status = request("GET", "/panel/api/server/status")
    if status.get("xray", {}).get("state") != "running":
        raise RuntimeError("Xray did not return to running state after route assertion rollback")
    observed_route = route_test_snapshot("deny.example.net")
    if observed_route != expected_route:
        raise RuntimeError("active route decision differs from the pre-apply baseline after rollback")
    print("PASS real-panel negative E2E: original template, runtime state and route baseline restored")


def live_route_checks():
    # Overlaps deliberately verify precedence, not just category presence.
    return [
        ("domain", "deny.example.net", "block-out", "tcp", 443),
        ("domain", "vpn.example.net", "vpn-out", "tcp", 443),
        ("domain", "direct.example.net", "direct-out", "tcp", 443),
        ("domain", "geo.example.net", "vpn-out", "tcp", 443),
        ("ip", "198.51.100.1", "block-out", "tcp", 443),
        ("ip", "10.42.1.1", "block-out", "tcp", 443),
        ("ip", "203.0.113.1", "vpn-out", "tcp", 443),
        ("ip", "192.0.2.1", "direct-out", "tcp", 443),
        ("ip", "100.64.0.1", "vpn-out", "udp", 443),
        ("ip", "2001:db8::1", "vpn-out", "tcp", 443),
        ("ip", "fc00::1", "direct-out", "tcp", 443),
        ("ip", "10.1.2.3", "direct-out", "tcp", 443),
        ("domain", "example.org", "direct-out", "tcp", 443),
    ]


def verify_live_routes():
    for kind, destination, expected, network, port in live_route_checks():
        output = run_cli(
            "route-test-3xui", BASE_URL, kind, destination, expected, network, str(port)
        )
        print(f"PASS live route: {kind} {destination} -> {expected} ({network}/{port})")
        if "active Xray router selected" not in output:
            raise RuntimeError("route-test command did not confirm the active router decision")


def main():
    global PROCESS, ORIGINAL
    panel_env = os.environ.copy()
    panel_env.update({
        "ROUTEWEAVER_3XUI_TOKEN": TOKEN,
        "XUI_BIN_FOLDER": os.environ["XUI_BIN_FOLDER"],
        "XUI_DB_FOLDER": os.environ["XUI_DB_FOLDER"],
        "XUI_LOG_FOLDER": os.environ["XUI_LOG_FOLDER"],
    })
    PANEL_LOG.parent.mkdir(parents=True, exist_ok=True)
    with PANEL_LOG.open("w", encoding="utf-8") as log:
        PROCESS = subprocess.Popen(
            [str(XUI_BINARY)], cwd=os.environ["XUI_SOURCE_DIR"], env=panel_env,
            stdout=log, stderr=subprocess.STDOUT, text=True,
        )
        try:
            wait_for_panel()
            ORIGINAL = get_template()
            asset_dir = pathlib.Path(os.environ["XUI_BIN_FOLDER"])
            stock_geo_hashes = {
                name: hashlib.sha256((asset_dir / name).read_bytes()).hexdigest()
                for name in ("geosite.dat", "geoip.dat")
            }
            prepare_compatible_test_template()
            pre_apply_template = get_template()
            rollback_route_baseline = route_test_snapshot("deny.example.net")
            run_cli(
                "plan-3xui", BASE_URL, str(DATA_ROOT), str(PREVIEW)
            )
            checks_path = pathlib.Path("/tmp/routeweaver-3xui-route-checks.json")
            checks = []
            for kind, destination, expected, network, port in live_route_checks():
                check = {"expectedOutboundTag": expected, "network": network, "port": port}
                check[kind] = destination
                checks.append(check)
            checks_path.write_text(json.dumps({"checks": checks}, indent=2), encoding="utf-8")

            # Force an intentional live route mismatch on the disposable panel.
            # The expected tag exists, so preflight passes and the transaction
            # must reach active Xray routeTest, then restore the saved template.
            bad_checks = json.loads(checks_path.read_text(encoding="utf-8"))
            bad_checks["checks"][0]["expectedOutboundTag"] = "vpn-out"
            bad_checks_path = pathlib.Path("/tmp/routeweaver-3xui-route-checks-negative.json")
            bad_checks_path.write_text(json.dumps(bad_checks, indent=2), encoding="utf-8")
            negative_output = run_cli_expect_failure(
                "apply-3xui", "--confirm", BASE_URL, str(DATA_ROOT),
                str(PREVIEW), str(XRAY_BINARY),
                "/tmp/3x-ui-e2e/rollback-backup.json", str(bad_checks_path),
            )
            if "active Xray route assertion failed" not in negative_output:
                raise RuntimeError("negative apply failed before the active route assertion stage")
            if "original template and runtime state verified" not in negative_output or "route baseline verified" not in negative_output:
                raise RuntimeError("negative apply did not report a verified rollback")
            verify_rollback_baseline(pre_apply_template, rollback_route_baseline)

            run_cli(
                "apply-3xui", "--confirm", BASE_URL, str(DATA_ROOT),
                str(PREVIEW), str(XRAY_BINARY), str(BACKUP), str(checks_path),
            )
            verify_live_routes()
            # Both stock databases must remain byte-for-byte unchanged. The panel
            # must additionally list the exact versioned resources from this bundle.
            for name, digest in stock_geo_hashes.items():
                current = hashlib.sha256((asset_dir / name).read_bytes()).hexdigest()
                if current != digest:
                    raise RuntimeError(f"stock Xray GeoData file was modified: {name}")
            latest = json.loads((DATA_ROOT / "build" / "latest.json").read_text())
            release_dir = DATA_ROOT / "build" / latest["release_dir"]
            manifest = json.loads((release_dir / "manifest.json").read_text())
            visible_files = {item.get("name") for item in request("GET", "/panel/api/xray/geodata/files")}
            for kind, key in (("geosite", "geosite_alias"), ("geoip", "geoip_alias")):
                alias = manifest.get(key, "")
                if alias:
                    expected = f"{kind}_{alias}.dat"
                    if expected not in visible_files:
                        raise RuntimeError(f"3x-ui does not list installed custom GeoData file: {expected}")
            print("PASS real-panel GeoData E2E: custom resources visible; stock GeoData unchanged")
            status = request("GET", "/panel/api/server/status")
            if status.get("xray", {}).get("state") != "running":
                raise RuntimeError("Xray did not remain running after live route assertions")
            print("PASS: real 3x-ui API write, read-back, Xray hot-apply and live route assertions")
        finally:
            # The runner is disposable, but restore the original template to
            # exercise the same API restoration path before stopping the panel.
            if ORIGINAL is not None and PROCESS.poll() is None:
                try:
                    # Custom RouteWeaver files are immutable and unreferenced
                    # after template rollback; stock GeoData was never replaced.
                    update_template(*ORIGINAL)
                except Exception:
                    print("WARNING: isolated panel cleanup restore failed", file=sys.stderr)
            if PROCESS.poll() is None:
                PROCESS.terminate()
                try:
                    PROCESS.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    PROCESS.kill()
                    PROCESS.wait(timeout=5)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(f"3x-ui isolated E2E failed: {exc}", file=sys.stderr)
        if pathlib.Path(PANEL_LOG).exists():
            lines = pathlib.Path(PANEL_LOG).read_text(errors="replace").splitlines()
            print("\n".join(lines[-80:]), file=sys.stderr)
        sys.exit(1)
