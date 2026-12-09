#!/usr/bin/env python3
"""Read-only quality audit for the public Antifilter domains feed.

The feed is held in memory only, never written to disk, uploaded, or published.
This script intentionally validates the same conservative ASCII domain syntax
as internal/routing.NormalizeDomain.
"""
from __future__ import annotations

import hashlib
import ipaddress
import re
import sys
import time
import urllib.error
import urllib.request
from dataclasses import dataclass
from typing import Iterable

FEED_URL = "https://antifilter.download/list/domains.lst"
MAX_BYTES = 50 * 1024 * 1024
MIN_UNIQUE = 100_000  # Historical safeguard; reassess after observing current feed.
TIMEOUT_SECONDS = 30
RETRIES = 2
DOMAIN_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$")
IPV4_RE = re.compile(r"^[0-9.]+$")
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


def is_domain(value: str) -> bool:
    value = value.lower().removesuffix(".")
    if not value or len(value) > 253 or "://" in value or any(c in value for c in "/*:@[]"):
        return False
    try:
        ipaddress.ip_address(value)
        return False
    except ValueError:
        pass
    for label in value.split("."):
        if not label or len(label) > 63 or label.startswith("-") or label.endswith("-"):
            return False
        if not all(("a" <= ch <= "z") or ("0" <= ch <= "9") or ch == "-" for ch in label):
            return False
    return True
