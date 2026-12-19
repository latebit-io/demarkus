---
layout: guide
title: Install on Linux
description: Install the Demarkus server and client on Linux. Set up certificates, run the systemd service, or serve a read-only knowledge base.
permalink: /install/linux/
anchor: install-on-linux
heading: Install on
accent: Linux
symbol: terminal
intro: >-
  Run a server on Linux or use the command-line tools to read and write knowledge documents. For local agent memory, [install the plugin](/install/#memory-for-your-agent). It sets up the server for you.
---

## Install the server and client
{: #quick-install-server--client }

The server listens on all network interfaces by default. Review
[who can read your documents](/security/#authentication) before adding data.

The installer needs permission to write to `/usr/local/bin` and set up a
systemd service. Run `bash` with `sudo` so those permissions apply to the installer.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | sudo bash
```

You get the server, token and publishing tools, command-line client,
terminal browser, and MCP server. [See what each tool does](/ecosystem/#binaries).

Add `--with-library` to let people read documents in a browser. To give teams
separate spaces and single sign-on, [set up a knowledge system](/install/stack/).

## Use a Let’s Encrypt certificate
{: #with-lets-encrypt-tls }

Point your domain at the server and allow incoming TCP traffic on port 80
so Let’s Encrypt can verify the domain. Replace `yourdomain.com` below.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  sudo bash -s -- --domain yourdomain.com --root /srv/site
```

The installer runs Certbot, configures the server, and schedules renewals.
After renewal, `SIGHUP` tells the server to load the new certificate while
it’s running.

## Use your own TLS certificate
{: #with-your-own-tls-certificate }

Supply the paths to your certificate and private key.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  sudo bash -s -- --tls-cert /path/to/cert.pem --tls-key /path/to/key.pem
```

## Client only

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  bash -s -- --client-only
```

You can run this without `sudo`. If the installer can’t write to
`/usr/local/bin`, it uses `~/.local/bin`.

## Run a read-only server
{: #read-only-server-maximum-security }

If visitors only need to read your documents, use the read-only installer.
For a public site, get the certificate first. This installer copies an
existing Let’s Encrypt certificate for the domain you specify.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install-readonly.sh | \
  sudo bash -s -- --domain yourdomain.com
```

It runs the server in a read-only directory tree using `chroot`. Publish
changes on the host with [`demarkus-publish`](/security/#publishing-content-locally).

## What the installer does

- Downloads binaries for `linux/amd64`, `linux/arm64`, or `linux/arm` from GitHub Releases
- Verifies checksums before installing
- Creates a systemd service at `/etc/systemd/system/demarkus.service`
- Enables and starts the service

## Firewall

To accept connections from other computers, allow UDP traffic on port 6309.
For example, if you use UFW, run this command.

```bash
sudo ufw allow 6309/udp
```

## Manage the service
{: #managing-the-service }

Use the line for the action you want. The last command follows the logs.

```bash
sudo systemctl status demarkus
sudo systemctl restart demarkus
sudo systemctl stop demarkus
journalctl -u demarkus -f
```

## Upgrade

```bash
sudo demarkus-install update
```

You can also run the installer again. It keeps your tokens, certificates, and documents.

## Uninstall

[Check what the uninstaller removes](/upgrade/#uninstall) before you run it.

```bash
sudo demarkus-install uninstall
```

## Build from source

Install Go 1.27 or later, then build the project.

```bash
git clone https://github.com/latebit-io/demarkus.git
cd demarkus
make all
```

## Related

- [Host a public site](/scenarios/public-hub/)
- [Install a knowledge system](/install/stack/)
- [Troubleshooting](/troubleshooting/)
