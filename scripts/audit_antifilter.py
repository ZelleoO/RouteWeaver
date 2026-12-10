#!/usr/bin/env python3
"""Read-only quality audit for Antifilter domains.lst; never stores or publishes feed data."""
from __future__ import annotations

import hashlib
import ipaddress
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass

import idna

FEED_URL = "https://antifilter.download/list/domains.lst"
MAX_BYTES = 50 * 1024 * 1024
MIN_UNIQUE = 1_000_000
MAX_INVALID_ENTRIES = 2_500
MAX_INVALID_PERCENT = 0.2  # Percentage points, not a fraction.
TIMEOUT_SECONDS = 30
RETRIES = 2
SAMPLE_LIMIT = 10


@dataclass
class Audit:
    byte_count: int
    sha256: str
    physical_lines: int
    data_lines: int
    comments: int
    blank_lines: int
    unique_domains: int
    duplicates: int
    invalid: int
    ip_like: int
    url_like: int
    wildcard_like: int
    first_record_length: int
    last_record_length: int
    invalid_samples: list[str]
    invalid_reasons: dict[str, int]
    invalid_characters: dict[str, int]
    underscore_records: int
    underscore_first_label: int
    underscore_other_label: int
    underscore_embedded: int
    invalid_ascii_ldh: int
    invalid_xn_alabels: int
    invalid_xn_alabel_errors: dict[str, int]


def normalize_domain(value: str) -> str | None:
    value = value.strip().lower().removesuffix(".")
    if not value or len(value) > 253 or "://" in value or any(c in value for c in "/*:@[]"):
        return None
    try:
        ascii_value = idna.encode(value, uts46=True, std3_rules=True, transitional=False).decode("ascii").lower()
    except idna.IDNAError:
        return None
    try:
        ipaddress.ip_address(ascii_value)
        return None
    except ValueError:
        pass
    if len(ascii_value) > 253:
        return None
    for label in ascii_value.split("."):
        if not label or len(label) > 63 or label.startswith("-") or label.endswith("-"):
            return None
    return ascii_value


def is_domain(value: str) -> bool:
    return normalize_domain(value) is not None

def invalid_reason(value: str) -> str:
    if any(ch.isspace() for ch in value):
        return "embedded-whitespace"
    if "://" in value:
        return "url"
    try:
        ipaddress.ip_address(value)
        return "ip-address"
    except ValueError:
        pass
    if "*" in value or "/" in value:
        return "wildcard-or-cidr-syntax"
    if any(ord(ch) > 127 for ch in value):
        return "invalid-idn"
    if len(value.rstrip(".")) > 253:
        return "domain-too-long"
    labels = value.lower().removesuffix(".").split(".")
    for label in labels:
        if label.startswith("xn--"):
            try:
                idna.decode(label, uts46=True, std3_rules=True)
            except idna.IDNAError:
                return "invalid-idna-label"
        if len(label) >= 4 and label[2:4] == "--" and not label.startswith("xn--"):
            return "invalid-dns-label"
        if not label or len(label) > 63 or label.startswith("-") or label.endswith("-"):
            return "invalid-dns-label"
    return "unsupported-character"



def analyze(data: bytes) -> Audit:
    if not data:
        raise ValueError("feed is empty")
    if len(data) > MAX_BYTES:
        raise ValueError(f"feed exceeds {MAX_BYTES} byte limit")
    try:
        decoded = data.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise ValueError(f"feed is not valid UTF-8 (byte offset {exc.start})") from exc

    seen: set[str] = set()
    physical = data_lines = comments = blanks = duplicates = invalid = 0
    ip_like = url_like = wildcard_like = 0
    samples: list[str] = []
    reasons: dict[str, int] = {}
    bad_characters: dict[str, int] = {}
    underscore_records = 0
    underscore_first_label = 0
    underscore_other_label = 0
    underscore_embedded = 0
    invalid_ascii_ldh = 0
    invalid_xn_alabels = 0
    invalid_xn_alabel_errors: dict[str, int] = {}
    first_len = last_len = 0

    for line_no, raw in enumerate(decoded.splitlines(), 1):
        physical += 1
        if len(raw.encode("utf-8")) > 1024 * 1024:
            raise ValueError(f"line {line_no} exceeds the 1 MiB parser limit")
        value = raw.strip()
        if not value:
            blanks += 1
            continue
        if value.startswith("#"):
            comments += 1
            continue
        data_lines += 1
        if data_lines == 1:
            first_len = len(value)
        last_len = len(value)
        if "://" in value:
            url_like += 1
        elif "*" in value or "/" in value:
            wildcard_like += 1
        elif ":" in value or (
            value.count(".") == 3 and all(part.isdigit() for part in value.split("."))
        ):
            ip_like += 1

        normalized = normalize_domain(value)
        if normalized is None:
            invalid += 1
            reason = invalid_reason(value)
            reasons[reason] = reasons.get(reason, 0) + 1
            lowered = value.lower()
            if all(char in "abcdefghijklmnopqrstuvwxyz0123456789-." for char in lowered):
                invalid_ascii_ldh += 1
            for label in lowered.split("."):
                if label.startswith("xn--"):
                    invalid_xn_alabels += 1
                    try:
                        idna.decode(label, uts46=True, std3_rules=True)
                    except idna.IDNAError as exc:
                        match = re.search(r"U\+[0-9A-Fa-f]{4,6}", str(exc))
                        code = type(exc).__name__ + (":" + match.group(0).upper() if match else "")
                        invalid_xn_alabel_errors[code] = invalid_xn_alabel_errors.get(code, 0) + 1
            if "_" in value:
                underscore_records += 1
                for index, label in enumerate(value.split(".")):
                    if "_" not in label:
                        continue
                    if label.startswith("_") and index == 0:
                        underscore_first_label += 1
                    elif label.startswith("_"):
                        underscore_other_label += 1
                    else:
                        underscore_embedded += 1
            if reason == "unsupported-character":
                for char in set(value):
                    if not (("a" <= char.lower() <= "z") or ("0" <= char <= "9") or char in "-."):
                        key = repr(char)
                        bad_characters[key] = bad_characters.get(key, 0) + 1
            if len(samples) < SAMPLE_LIMIT:
                samples.append(f"line {line_no}: {reason} (length={len(value)})")
            continue
        if normalized in seen:
            duplicates += 1
        else:
            seen.add(normalized)

    if data_lines == 0:
        raise ValueError("feed has no data records")
    return Audit(
        byte_count=len(data),
        sha256=hashlib.sha256(data).hexdigest(),
        physical_lines=physical,
        data_lines=data_lines,
        comments=comments,
        blank_lines=blanks,
        unique_domains=len(seen),
        duplicates=duplicates,
        invalid=invalid,
        ip_like=ip_like,
        url_like=url_like,
        wildcard_like=wildcard_like,
        first_record_length=first_len,
        last_record_length=last_len,
        invalid_samples=samples,
        invalid_reasons=reasons,
        invalid_characters=bad_characters,
        underscore_records=underscore_records,
        underscore_first_label=underscore_first_label,
        underscore_other_label=underscore_other_label,
        underscore_embedded=underscore_embedded,
        invalid_ascii_ldh=invalid_ascii_ldh,
        invalid_xn_alabels=invalid_xn_alabels,
        invalid_xn_alabel_errors=invalid_xn_alabel_errors,
    )


class SameHostHTTPSRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        old = urllib.parse.urlsplit(req.full_url)
        new = urllib.parse.urlsplit(newurl)
        if (
            new.scheme != "https"
            or new.hostname != old.hostname
            or new.username is not None
            or new.password is not None
            or new.port not in (None, 443)
            or new.fragment
        ):
            raise urllib.error.HTTPError(newurl, code, "unsafe redirect rejected", headers, fp)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def fetch() -> tuple[bytes, str]:
    opener = urllib.request.build_opener(SameHostHTTPSRedirect())
    request = urllib.request.Request(
        FEED_URL,
        headers={
            "User-Agent": "RouteWeaver-read-only-source-audit/1.0",
            "Accept": "text/plain",
        },
    )
    last_error: Exception | None = None
    for attempt in range(RETRIES + 1):
        try:
            with opener.open(request, timeout=TIMEOUT_SECONDS) as response:
                if urllib.parse.urlsplit(response.geturl()).scheme != "https":
                    raise ValueError("final response URL is not HTTPS")
                length = response.headers.get("Content-Length")
                if length and int(length) > MAX_BYTES:
                    raise ValueError(f"Content-Length exceeds {MAX_BYTES} byte limit")
                body = bytearray()
                while True:
                    chunk = response.read(1024 * 1024)
                    if not chunk:
                        break
                    body.extend(chunk)
                    if len(body) > MAX_BYTES:
                        raise ValueError(f"feed exceeds {MAX_BYTES} byte limit")
                return bytes(body), response.headers.get("Content-Type", "unspecified")
        except Exception as exc:  # noqa: BLE001 - bounded network diagnostics.
            last_error = exc
            if attempt < RETRIES:
                time.sleep(2 ** attempt)
    raise RuntimeError(f"unable to fetch {FEED_URL} after {RETRIES + 1} attempts: {last_error}")



def threshold_failures(unique_domains: int, invalid: int, data_lines: int) -> list[str]:
    if data_lines <= 0:
        return ["feed contains no data records"]
    failures = []
    invalid_percent = invalid / data_lines * 100
    if invalid > MAX_INVALID_ENTRIES:
        failures.append(f"invalid record count {invalid} exceeds max_invalid_entries {MAX_INVALID_ENTRIES}")
    if invalid_percent > MAX_INVALID_PERCENT:
        failures.append(f"invalid record rate {invalid_percent:.4f}% exceeds max_invalid_percent {MAX_INVALID_PERCENT:.4f}%")
    if unique_domains < MIN_UNIQUE:
        failures.append(f"unique domain count {unique_domains} is below safeguard {MIN_UNIQUE}")
    return failures



def main() -> int:
    try:
        body, content_type = fetch()
        result = analyze(body)
    except Exception as exc:  # noqa: BLE001
        print(f"ANTIFILTER AUDIT: FETCH/VALIDATION ERROR: {exc}", file=sys.stderr)
        return 2

    print("Antifilter domains.lst — read-only audit")
    print(f"URL: {FEED_URL}")
    print(f"Content-Type: {content_type}")
    print(f"Bytes: {result.byte_count}")
    print(f"SHA256: {result.sha256}")
    print(f"Physical lines: {result.physical_lines}")
    print(f"Data records: {result.data_lines}")
    print(f"Unique valid domains: {result.unique_domains}")
    print(f"Duplicates: {result.duplicates}")
    print(f"Invalid records: {result.invalid}")
    print(f"Blank/comment lines: {result.blank_lines}/{result.comments}")
    print(f"IP-like/URL-like/wildcard-like records: {result.ip_like}/{result.url_like}/{result.wildcard_like}")
    print(f"First/last record lengths: {result.first_record_length}/{result.last_record_length}")
    if result.invalid_reasons:
        print("Invalid record classes:")
        for reason, count in sorted(result.invalid_reasons.items()):
            print(f"  - {reason}: {count}")
    print(f"Underscore records: {result.underscore_records} (first-label: {result.underscore_first_label}; other leading labels: {result.underscore_other_label}; embedded: {result.underscore_embedded})")
    print(f"Invalid ASCII LDH-only / xn-- A-label records: {result.invalid_ascii_ldh}/{result.invalid_xn_alabels}")
    if result.invalid_xn_alabel_errors:
        print("Invalid xn-- A-label error codes: " + ", ".join(f"{key}={value}" for key, value in sorted(result.invalid_xn_alabel_errors.items())))
    if result.invalid_characters:
        print("Unsupported ASCII character occurrence counts (no records shown):")
        for char, count in sorted(result.invalid_characters.items()):
            print(f"  - {char}: {count}")
    if result.invalid_samples:
        print("Invalid samples (record values intentionally redacted):")
        for sample in result.invalid_samples:
            print(f"  - {sample}")

    failures = threshold_failures(result.unique_domains, result.invalid, result.data_lines)
    invalid_percent = result.invalid / result.data_lines * 100
    if result.duplicates:
        print("NOTE: duplicates are counted and deduplicated for statistics.")
    print(f"Bounded-skip policy: rejected {result.invalid}/{result.data_lines} records ({invalid_percent:.4f}%), limits {MAX_INVALID_ENTRIES} and {MAX_INVALID_PERCENT:.4f}%.")
    if failures:
        print("AUDIT RESULT: REVIEW REQUIRED — " + "; ".join(failures))
        return 1
    print("AUDIT RESULT: BOUNDED SKIP PASSED; malformed records remain excluded and legal redistribution remains unapproved.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
