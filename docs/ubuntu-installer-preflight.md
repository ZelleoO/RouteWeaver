# Ubuntu installer preflight

> Status: first read-only installer component. This is not a complete installer and does not apply routing configuration.

Build the helper from source for development:

```bash
go run ./cmd/routeweaver-installer check
```

The check reports whether the host matches the first supported target: Ubuntu Server 24.04 LTS on amd64 or arm64, with PID 1 running systemd and the `systemctl` and `ss` utilities available.

The command reads the OS identity and checks the systemd runtime marker and executable availability. It does not invoke systemctl, contact 3x-ui, read Xray configuration, request credentials, install packages, create files, change services, or modify networking.

A successful preflight is only a host-compatibility result. It does not mean that 3x-ui, Xray, a VPN outbound, routing rules, or the full RouteWeaver installer are ready.

The preflight accepts either a regular `/etc/os-release` file or Ubuntu's standard relative symlink to `/usr/lib/os-release`. Other symlink targets and oversized files are rejected. The file is parsed as data; shell code is never sourced or executed. Unsupported systems fail closed with machine-readable JSON diagnostics.
