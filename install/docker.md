---
layout: guide
title: Install with Docker
description: Run a Demarkus server in Docker, store knowledge documents on the host, and configure TLS and access tokens with Docker Compose.
permalink: /install/docker/
anchor: install-with-docker
heading: Install with
accent: Docker
symbol: box
intro: >-
  Run the server in a container and keep your knowledge documents on the host. The image supports `linux/amd64`, `linux/arm64`, and `linux/arm/v7`.
---

```
ghcr.io/latebit-io/demarkus-server:latest
```

## Quick start

Create a directory on the host for your documents. The container runs as user
and group `65532:65532`. Give that user write access to the folder. For
example, on a Linux host, create an empty directory for a new server.

```bash
sudo install -d -m 750 -o 65532 -g 65532 /srv/site
```

This example mounts `/srv/site` as `/data`. It binds UDP port 6309 to the
loopback address for a local test.

```bash
docker run -d \
  --name demarkus \
  -p 127.0.0.1:6309:6309/udp \
  -v /srv/site:/data \
  ghcr.io/latebit-io/demarkus-server:latest \
  -root /data
```

On the host, [install the client tools](/install/#binaries) and check
that the server responds.

```bash
demarkus --insecure mark://127.0.0.1:6309/health
```

The `/health` check works even when the folder is empty. The local test
uses `--insecure` because the server starts with a self-signed certificate.

## Use your own TLS certificate
{: #with-tls }

The following commands are alternative ways to start the container. Choose
one configuration for your server. The examples below publish port 6309
on all interfaces, so restrict network access to protect private documents.

Mount the certificate and key as read-only. Make sure user `65532` can
traverse the mounted directories and read both files. Keep the key private.
For example, use a dedicated group with read access and file mode `0640`.

```bash
docker run -d \
  --name demarkus \
  -p 6309:6309/udp \
  -v /srv/site:/data \
  -v /etc/certs:/certs:ro \
  ghcr.io/latebit-io/demarkus-server:latest \
  -root /data \
  -tls-cert /certs/fullchain.pem \
  -tls-key /certs/privkey.pem
```

## Allow writes
{: #with-write-tokens }

Create a token on the host. Save the value the command prints so the
client can use it to publish documents. The server reads the token file from
the mounted directory. On Linux, create the file as root and allow the
container’s group to read it.

```bash
sudo demarkus-token generate -label docker -paths "/**" -ops publish -tokens /srv/site/tokens.toml
sudo chgrp 65532 /srv/site/tokens.toml
sudo chmod 640 /srv/site/tokens.toml
```

```bash
docker run -d \
  --name demarkus \
  -p 6309:6309/udp \
  -v /srv/site:/data \
  ghcr.io/latebit-io/demarkus-server:latest \
  -root /data \
  -tokens /data/tokens.toml
```

## Docker Compose

This example combines a certificate and write tokens. Replace
`yourdomain.com` in both paths, then save the file as `compose.yaml`.
Check that user `65532` can follow the Let’s Encrypt symlinks and read
the target files, including after a renewal.

```yaml
services:
  demarkus:
    image: ghcr.io/latebit-io/demarkus-server:latest
    restart: unless-stopped
    ports:
      - "6309:6309/udp"
    volumes:
      - /srv/site:/data
      - /etc/letsencrypt:/etc/letsencrypt:ro
    command:
      - -root
      - /data
      - -tls-cert
      - /etc/letsencrypt/live/yourdomain.com/fullchain.pem
      - -tls-key
      - /etc/letsencrypt/live/yourdomain.com/privkey.pem
      - -tokens
      - /data/tokens.toml
```

Start the service in the background.

```bash
docker compose up -d
```

## Certificate renewal (Let's Encrypt)

After Certbot renews a certificate, send `SIGHUP` to load it without
restarting the server. For a container named `demarkus`, use this command.

```bash
docker kill --signal=HUP demarkus
```

For a Compose service, use the service name.

```bash
docker compose kill -s HUP demarkus
```

## Upgrading

Pull the current image and start the Compose service again. The mounted
directory keeps your documents and token file across upgrades.

```bash
docker pull ghcr.io/latebit-io/demarkus-server:latest
docker compose up -d
```

## <span id="notes">Container behavior</span>
{: #container-behavior }

- The image contains only `demarkus-server` and `demarkus`. Run shell commands on the host.
- The server listens on UDP port 6309. Use a Mark client for health checks. HTTP probes won’t work.
- For multiple team spaces and sign-in, [deploy a knowledge system](/install/stack/) using the `ghcr.io/latebit-io/demarkus-knowledge` image.

## Related

- [Install on Linux](/install/linux/)
- [Run a public server](/scenarios/public-hub/)
- [Troubleshooting](/troubleshooting/)
