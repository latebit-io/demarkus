---
layout: guide
title: Install on Windows (WSL2)
description: Use Demarkus on Windows with WSL2. Set up the client or server and check the connection from Linux or PowerShell.
permalink: /install/windows/
anchor: install-on-windows-wsl2
heading: Install on
accent: Windows (WSL2)
symbol: windows
intro: >-
  On Windows, Demarkus runs inside the Windows Subsystem for Linux (WSL2). Already have a Linux terminal in WSL2? Skip the first step.
---

## Prerequisites

### 1. Enable WSL2

Open PowerShell as an administrator and install WSL.

```powershell
wsl --install
```

Restart Windows if prompted. Open Ubuntu from the Start menu or run `wsl`
in PowerShell to start the default Linux distribution.

### 2. Enable systemd (server only)

Skip this step if you only need the client or if systemd is already running.
For a server install, check `/etc/wsl.conf` in your Linux terminal. If it
already has a `[boot]` section, set `systemd=true` there. Otherwise, add one.

```bash
sudo tee -a /etc/wsl.conf >/dev/null <<'EOF'

[boot]
systemd=true
EOF
```

Save your work in WSL. In PowerShell, stop WSL so it can reload the settings.

```powershell
wsl --shutdown
```

Reopen WSL and check that systemd is running.

```bash
systemctl is-system-running
```

## Install inside WSL2

Run one of the following commands in your Linux terminal.

### Client only

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | bash -s -- --client-only
```

### Server and client
{: #full-server--client }

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | sudo bash
```

## Access from Windows

If you installed a local server with the default self-signed certificate,
check it from inside WSL2.

```bash
demarkus --insecure mark://localhost:6309/health
```

You can run the same check from PowerShell or Command Prompt through `wsl`.

```powershell
wsl demarkus --insecure mark://localhost:6309/health
```

Demarkus uses QUIC over UDP. Windows `netsh interface portproxy` only forwards
TCP. To reach the server from other computers, configure [WSL mirrored networking](https://learn.microsoft.com/en-us/windows/wsl/networking#mirrored-mode-networking)
and its firewall, or deploy the server on a Linux host.

## Related

- [Linux install](/install/linux/)
- [Troubleshooting](/troubleshooting/)
