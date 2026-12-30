---
layout: guide
title: Public server
description: Publish knowledge documents on your domain, check the connection, and link to other Demarkus servers from a shared directory.
permalink: /scenarios/public-hub/
anchor: public-server
heading: Public
accent: server
symbol: globe
intro: >-
  Publish guides, specifications, or design decisions on your own domain. Anyone with a Mark client can read them. Add a [web library](/library/) for readers who prefer a browser.
---

## What you need
{: #you-need }

- A Linux host, such as a server running Ubuntu 22.04 or later
- A domain name that points to the host
- TCP port 80 for Let’s Encrypt and UDP port 6309 for Demarkus

## Set up

If you use UFW, open both ports before you request a certificate.

```bash
sudo ufw allow 6309/udp
sudo ufw allow 80/tcp
```

Replace `yourdomain.com` with your domain. Add `--with-library` to the
install command if you’d like a read-only library.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  sudo bash -s -- --domain yourdomain.com --root /srv/site
```

The installer gets a certificate, starts the systemd service, and
schedules renewals. From another computer with the
[client tools](/install/#binaries), check that the server responds.

```bash
demarkus mark://yourdomain.com/health
```

## Publish a knowledge document
{: #publish }

**On the server**, use `demarkus-publish` with permission to write to
the content folder. This works even if the server accepts
[read requests only](/security/#read-only-mode-maximum-lockdown).

```bash
sudo -u demarkus demarkus-publish -root /srv/site -path /index.md -body "# Welcome"
```

**From another computer**, you need a token. Generate one on the server
and reload the service.

```bash
sudo demarkus-token generate -label writer -paths "/**" -ops publish -tokens /etc/demarkus/tokens.toml
sudo systemctl restart demarkus
```

On your computer, set `TOKEN` to the value the generator printed. This
example uses `-expected-version 0` to create a page only if it’s new.

```bash
demarkus -X PUBLISH -auth "$TOKEN" -expected-version 0 \
  -body "# A new page" mark://yourdomain.com/new-page.md
```

To update a page, use its current version number or run `demarkus edit`.

## Link to other servers
{: #be-a-hub }

A hub links to knowledge documents on other servers. Add `mark://`
links to your index, then publish `/.well-known/agent-manifest.md` with
the purpose of your site, important paths, and how to contribute.
Agents can read that guide with `mark_fetch`.

An agent can use `mark_explore` with a `depth` to follow links across
servers. To save the resulting [map](/graph/) as Markdown, use the
command line:

```bash
demarkus graph -depth 3 mark://yourdomain.com/index.md
demarkus graph export -o graph.md
```

The file includes every server you’ve mapped from this computer. Check it
before you publish it.

## Check the service
{: #operate }

The first command shows the service status. The second follows the logs.

```bash
sudo systemctl status demarkus
journalctl -u demarkus -f
```

[Linux setup](/install/linux/) · [Security](/security/) · [Troubleshooting](/troubleshooting/)
