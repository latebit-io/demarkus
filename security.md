---
layout: guide
title: Security and access
description: Learn who can read or change knowledge documents, how access tokens work, and how to run a read-only server.
permalink: /security/
nav: docs
anchor: security-model
heading: Security
accent: and access
section: Hosting
symbol: shield
intro: >-
  The [memory plugin](/memory/) stores your knowledge documents on your computer by default. If you run a standalone server, anyone who can reach it can read documents unless you restrict access. Writers need a token.
---

## What the server does
{: #attack-surface }

The server stores Markdown and keeps a history of changes. It treats
documents as text. Scripts and templates in them never run on the server.

- The [Mark Protocol](/about/) uses QUIC with TLS. Use a trusted certificate for a public server. The built-in self-signed certificate is for local testing.
- A standalone server stores documents in a content directory. A team knowledge system uses a Google Cloud Storage bucket for each space.
- Requests stay within the selected space. Each request can contain up to 1 MiB of content and 64 KiB of request metadata.
- The server limits requests by IP address and sends logs to standard error. On Linux, systemd collects the logs in the journal.
- The protocol itself uses no cookies. The [library](#knowledge-system) handles browser sign-in separately.

## Who can read and write
{: #authentication }

For a standalone server, create an access token with
`demarkus-token generate`. The token grants specific permissions on paths
you choose. The server keeps a SHA-256 hash of the token, and the log
identifies each write by its token label.

| Permission | What it controls |
|---|---|
| `read` | Restricts reads on matching paths. Other paths stay open unless another rule covers them. |
| `publish` | Allows the holder to create, update, append to, and archive documents on matching paths. |
| `govern` | Covers governance documents under `/.well-known/demarkus/`. |

For example, `/docs/*` covers one level under `/docs/`. Use `/docs/**` to
include nested folders. See [how to set up team tokens](/scenarios/team/#tokens).

**Before you revoke a read token**, make sure another read token covers
every path you want to keep private. Removing the last read rule for a
path opens it to anyone who can reach the server.

Remove the old token entry from the server’s token file and send `SIGHUP`
to reload it. Check that the old token no longer works and that private
paths still require a token.

## If someone gets a write token
{: #what-a-compromised-token-gets-you }

Someone with the token can change or archive documents in its permitted
folders. The token doesn’t give them a shell on the server.

Each save creates a version. **A writer can remove older versions** by
setting `retention` on a document they can change. The server logs the range
of versions it prunes and the writer’s label.

Give each person a separate token, limit it to the folders they need,
and review the logs for unexpected changes. Revoke and replace a token
if you think someone else has it.

## If someone gains control of the server
{: #what-a-compromised-server-gets-you }

Anyone controlling the server process can access the files available to
its service account. On a standard installation, that includes reading
and writing the documents in the content directory.

The Linux installer uses systemd to restrict access to the rest of the
host. The service gets a private temporary directory, limited write access,
and restrictions on gaining privileges or loading kernel modules.

## Linux service permissions
{: #systemd-hardening }

The installer adds the following settings to the systemd unit. This
example uses `/srv/site` as the content directory.

```ini
[Service]
ProtectSystem=strict
ReadWritePaths=/srv/site
PrivateTmp=yes
NoNewPrivileges=yes
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
```

`ProtectSystem=strict` makes the file system read-only for the service
with limited exceptions. Set `ReadWritePaths` to the same directory as
`DEMARKUS_ROOT`. The server needs only read access to its certificates
and token file.

`ProtectHome=yes` hides home directories. The installer leaves that setting
out if you store documents under `/home`, `/root`, or `/run/user`.

Check the settings on a running service with this command.

```bash
systemctl show demarkus -p ProtectSystem,ProtectHome,NoNewPrivileges,ReadWritePaths
```

### Existing installations
{: #existing-installs }

If an older service is missing these settings, `demarkus-install update`
can offer to add them. If the service fails to start with the new settings,
the helper restores the previous configuration.

## Run a read-only server
{: #read-only-mode-maximum-lockdown }

For a public knowledge base, you may want readers to browse while
you publish updates directly on the host. In read-only mode the server
rejects `PUBLISH`, `APPEND`, and `ARCHIVE` requests.

### Quick setup

Use the `-read-only` flag when starting the server.

```bash
demarkus-server -read-only -root /srv/site
```

You can also set the environment variable `DEMARKUS_READ_ONLY`.

```bash
DEMARKUS_READ_ONLY=1 demarkus-server -root /srv/site
```

### Block writes to disk
{: #chroot-install }

The Linux service can still write to the content directory. To block that
too, open an override file for the service.

```bash
sudo systemctl edit demarkus
```

Add these lines. The empty `ReadWritePaths` removes the exception for the
content directory.

```ini
[Service]
Environment=DEMARKUS_READ_ONLY=true
ReadWritePaths=
```

Restart the service to apply the change. Running the installer again keeps
the override file.

```bash
sudo systemctl restart demarkus
```

On a new host, write the same lines to
`/etc/systemd/system/demarkus.service.d/override.conf` before running the
installer, so the server never starts writable.

### Publish from the host
{: #publishing-content-locally }

Run `demarkus-publish` on the host as the service’s user, so the server can
still read and update the files later. The tool saves versions using the same
storage code as the server.

Set `-root` to the same directory as `DEMARKUS_ROOT`. The Linux installer
uses `/var/lib/demarkus` unless you pass `--root`.

```bash
sudo -u demarkus demarkus-publish -root /var/lib/demarkus -path /index.md -body "# Hello"
```

## Checks on knowledge documents
{: #content-checks }

- **Secrets** block a save. The message identifies the rule and line without repeating the secret. You must remove it to continue.
- **Personal data** triggers a warning in personal memory and blocks a save in a team knowledge base by default. For a reviewed false alarm, use `content-check-override: <reason>`.
- **Near-duplicates** prompt you to update the existing document. If the two documents serve different purposes, use `near-duplicate-override: <reason>` to keep both.

## Team sign-in and private memory
{: #knowledge-system }

In a [team knowledge base](/knowledge/), people sign in with the
organization’s identity provider using OpenID Connect. The gateway
checks access to each space.

- A space’s `allow` rules determine who can read it. Changes must also fall within the permitted `writeScope` paths.
- Hosted memory gives each person a private space. The server checks access when an agent reads a document, calls a tool, or follows links.
- The library keeps access tokens on the server. The browser receives a session cookie. Requests that change data include protection against cross-site request forgery. The library’s agent can read only what the signed-in reader can access.
- The gateway supports OAuth discovery, dynamic client registration, authorization codes with PKCE, tokens tied to a resource, and rotating refresh tokens.

Anyone who controls the knowledge server process could reach the spaces
and storage buckets its service identity can access.

## Choose an access model
{: #comparison }

| Setup | Who can read | Who can edit documents |
|---|---|---|
| [Personal wiki](/scenarios/personal-wiki/) | A local client with your read token | A local client with your publish token |
| [Standalone team server](/scenarios/team/) | Anyone who can reach an open path, or a token holder for a private path | People with tokens for the relevant paths |
| [Read-only server](#read-only-mode-maximum-lockdown) | Readers allowed by your network and read rules | A publisher with direct access to the files on the host |
| [Team knowledge base](/install/stack/) | Signed-in members with access to the space | Members with permission to write to those paths |

## Related

- [Install on Linux](/install/linux/)
- [Set up a public server](/scenarios/public-hub/)
- [Set publishing rules for your team](/knowledge/#policy)
