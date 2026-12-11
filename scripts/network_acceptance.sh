#!/usr/bin/env bash
set -euo pipefail

: "${EXPECTED_EGRESS_IPV4:?Set EXPECTED_EGRESS_IPV4 to the expected DIRECT or VPN public IPv4}"
EXPECTED_DNS_EGRESS_IPV4="${EXPECTED_DNS_EGRESS_IPV4:-$EXPECTED_EGRESS_IPV4}"
EXPECTED_QUIC_EGRESS_IPV4="${EXPECTED_QUIC_EGRESS_IPV4:-$EXPECTED_EGRESS_IPV4}"
EXPECTED_DOH_EGRESS_IPV4="${EXPECTED_DOH_EGRESS_IPV4:-$EXPECTED_EGRESS_IPV4}"
DNS_AUTH_NS="${DNS_AUTH_NS:-ns3.cloudflare.com}"
DNS_WHOAMI_NAME="${DNS_WHOAMI_NAME:-whoami.cloudflare.com}"
QUIC_URL="${QUIC_URL:-https://cloudflare.com/cdn-cgi/trace}"

command -v curl >/dev/null || { echo "curl is required" >&2; exit 2; }
command -v dig >/dev/null || { echo "dig is required" >&2; exit 2; }

probe_timeout="${NETWORK_PROBE_TIMEOUT_SECONDS:-20}"
if [[ ! "$probe_timeout" =~ ^[0-9]+$ ]] || (( probe_timeout < 1 || probe_timeout > 120 )); then
  echo "FAIL: NETWORK_PROBE_TIMEOUT_SECONDS must be an integer from 1 to 120" >&2
  exit 2
fi
# Bypass HTTP(S)_PROXY/ALL_PROXY: these probes must observe the host routing datapath, not an explicit proxy path.
curl_timeout_args=(--noproxy "*" --connect-timeout "$probe_timeout" --max-time "$probe_timeout")
curl_ipv4_args=(--ipv4)

echo "== HTTPS egress =="
https_ip="$(curl "${curl_timeout_args[@]}" "${curl_ipv4_args[@]}" --fail --silent --show-error https://api.ipify.org)"
printf 'Observed HTTPS egress: %s\n' "$https_ip"
if [[ "$https_ip" != "$EXPECTED_EGRESS_IPV4" ]]; then
  echo "FAIL: HTTPS egress does not match EXPECTED_EGRESS_IPV4" >&2
  exit 1
fi

echo
echo "== DNS source IP =="
dns_udp_ip="$(dig -4 +time=3 +tries=1 +noedns +short TXT "$DNS_WHOAMI_NAME" @"$DNS_AUTH_NS" | sed -E 's/^"([^"]+)".*/\1/' | head -n1)"
dns_tcp_ip="$(dig -4 +time=3 +tries=1 +noedns +tcp +short TXT "$DNS_WHOAMI_NAME" @"$DNS_AUTH_NS" | sed -E 's/^"([^"]+)".*/\1/' | head -n1)"
if [[ -z "$dns_udp_ip" || -z "$dns_tcp_ip" ]]; then
  echo "FAIL: DNS whoami UDP/TCP query returned no TXT answer" >&2
  exit 1
fi
printf 'Observed DNS UDP source: %s\nObserved DNS TCP source: %s\n' "$dns_udp_ip" "$dns_tcp_ip"
if [[ "$dns_udp_ip" != "$EXPECTED_DNS_EGRESS_IPV4" || "$dns_tcp_ip" != "$EXPECTED_DNS_EGRESS_IPV4" ]]; then
  echo "FAIL: DNS UDP/TCP source does not match EXPECTED_DNS_EGRESS_IPV4" >&2
  exit 1
fi

echo
echo "== DNS over HTTPS resolution =="
if ! curl --help all | grep -q -- '--doh-url'; then
  echo "FAIL: installed curl does not expose --doh-url support" >&2
  exit 2
fi
doh_ip="$(curl "${curl_timeout_args[@]}" "${curl_ipv4_args[@]}" --fail --silent --show-error --doh-url https://cloudflare-dns.com/dns-query --resolve cloudflare-dns.com:443:1.1.1.1 https://api.ipify.org)"
printf 'Observed DoH-resolved HTTPS egress: %s\n' "$doh_ip"
if [[ "$doh_ip" != "$EXPECTED_DOH_EGRESS_IPV4" ]]; then
  echo "FAIL: DoH-resolved HTTPS egress does not match EXPECTED_DOH_EGRESS_IPV4" >&2
  exit 1
fi

echo
echo "== QUIC / HTTP/3 =="
if ! curl --version | grep -q 'HTTP3'; then
  echo "FAIL: installed curl was built without HTTP/3 support" >&2
  exit 2
fi
trace_file="$(mktemp)"
trap 'rm -f "$trace_file"' EXIT
http_version="$(curl "${curl_timeout_args[@]}" "${curl_ipv4_args[@]}" --fail --silent --show-error --http3-only --output "$trace_file" --write-out '%{http_version}' "$QUIC_URL")"
if [[ "$http_version" != "3" ]]; then
  echo "FAIL: expected HTTP/3, curl negotiated HTTP version $http_version" >&2
  exit 1
fi
quic_ip="$(sed -n 's/^ip=//p' "$trace_file" | head -n1)"
printf 'Negotiated HTTP version: %s\nQUIC egress: %s\n' "$http_version" "$quic_ip"
if [[ "$quic_ip" != "$EXPECTED_QUIC_EGRESS_IPV4" ]]; then
  echo "FAIL: QUIC egress does not match EXPECTED_QUIC_EGRESS_IPV4" >&2
  exit 1
fi

if [[ -n "${EXPECTED_EGRESS_IPV6:-}" ]]; then
  echo
  echo "== HTTPS IPv6 egress =="
  ip6="$(curl "${curl_timeout_args[@]}" --ipv6 --fail --silent --show-error https://api64.ipify.org)"
  printf 'Observed IPv6 egress: %s\n' "$ip6"
  [[ "$ip6" == "$EXPECTED_EGRESS_IPV6" ]] || { echo "FAIL: IPv6 egress mismatch" >&2; exit 1; }
fi

run_vpn_outage_probe() {
  local url="$1"
  local family="$2"
  local label="$3"
  local timeout_seconds="$4"
  local -a family_args=()
  case "$family" in
    ipv4) family_args=(--ipv4) ;;
    ipv6) family_args=(--ipv6) ;;
    *) echo "FAIL: unsupported VPN outage address family: $family" >&2; exit 2 ;;
  esac
  if [[ "$url" != https://* ]]; then
    echo "FAIL: VPN_OUTAGE_PROBE_URL for $label must use HTTPS" >&2
    exit 2
  fi
  echo
  echo "== VPN outage fail-closed probe ($label) =="
  # Explicitly test each address family so a working IPv6 path cannot hide
  # an IPv4 DIRECT fallback (or vice versa).
  set +e
  curl --noproxy "*" "${family_args[@]}" --silent --show-error --output /dev/null --connect-timeout "$timeout_seconds" --max-time "$timeout_seconds" "$url"
  local probe_status=$?
  set -e
  case "$probe_status" in
    0)
      echo "FAIL: Force-VPN destination remained reachable over $label while VPN outbound was unavailable" >&2
      exit 1
      ;;
    7|28)
      echo "PASS: Force-VPN destination connection failed over $label while VPN outbound was unavailable (curl exit $probe_status)"
      ;;
    *)
      echo "FAIL: VPN outage $label probe was inconclusive (curl exit $probe_status); expected connection refused/unreachable or timeout" >&2
      exit 1
      ;;
  esac
}

if [[ -n "${VPN_OUTAGE_PROBE_URL:-}" || -n "${VPN_OUTAGE_PROBE_URL_IPV6:-}" ]]; then
  timeout_seconds="${VPN_OUTAGE_TIMEOUT_SECONDS:-10}"
  if [[ ! "$timeout_seconds" =~ ^[1-9][0-9]?$ ]] || (( timeout_seconds > 60 )); then
    echo "FAIL: VPN_OUTAGE_TIMEOUT_SECONDS must be an integer from 1 to 60" >&2
    exit 2
  fi
  # VPN_OUTAGE_PROBE_URL is the IPv4 test; IPv6 is opt-in because not every
  # deployment has a working IPv6 datapath.
  if [[ -n "${VPN_OUTAGE_PROBE_URL:-}" ]]; then
    run_vpn_outage_probe "$VPN_OUTAGE_PROBE_URL" ipv4 "IPv4" "$timeout_seconds"
  fi
  if [[ -n "${VPN_OUTAGE_PROBE_URL_IPV6:-}" ]]; then
    run_vpn_outage_probe "$VPN_OUTAGE_PROBE_URL_IPV6" ipv6 "IPv6" "$timeout_seconds"
  fi
fi

if [[ -n "${EXPECTED_DNS_EGRESS_IPV6:-}" ]]; then
  echo
  echo "== DNS IPv6 source IP =="
  dns_ip6="$(dig -6 +time=3 +tries=1 +noedns +short TXT "$DNS_WHOAMI_NAME" @"$DNS_AUTH_NS" | sed -E 's/^"([^"]+)".*/\1/' | head -n1)"
  printf 'Observed DNS IPv6 source: %s\n' "$dns_ip6"
  [[ "$dns_ip6" == "$EXPECTED_DNS_EGRESS_IPV6" ]] || { echo "FAIL: DNS IPv6 source mismatch" >&2; exit 1; }
fi

echo
echo "PASS: HTTPS, DNS source IP and QUIC/HTTP3 egress match expected values"
