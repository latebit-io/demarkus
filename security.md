---
layout: default
title: Security and access
description: Learn who can read or change Demarkus notes, how access tokens work, and how to run a read-only server.
permalink: /security/
nav: docs
---

# Security and access
{: #security-model }

The [memory plugin](/memory/) keeps your notes on your computer by default.
If you run your own server, decide who should be able to reach it and
which notes they can read. A standalone server allows reads by default.
It requires a token to change a note.

## What the server does
{: #attack-surface }

The server stores Markdown and keeps a history of changes. It treats
notes as text. Scripts and templates in a note never run on the server.

- The [Mark Protocol](/about/) uses QUIC with TLS. Use a trusted certificate for a public server. The built-in self-signed certificate is for local testing.
- A standalone server stores notes in a content directory. A team knowledge system uses a Google Cloud Storage bucket for each space.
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
| `publish` | Allows the holder to create and update notes, append text, and archive notes on matching paths. |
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

Someone with the token can change or archive notes in its permitted
folders. The token doesn’t give them a shell on the server.

Each save creates a version. **A writer can remove older versions** by
setting `retention` on a note they can change. The server logs the range
of versions it prunes and the writer’s label.

Give each person a separate token, limit it to the folders they need,
and review the logs for unexpected changes. Revoke and replace a token
if you think someone else has it.

## If someone gains control of the server
{: #what-a-compromised-server-gets-you }

Anyone controlling the server process can access the files available to
its service account. On a standard installation, that includes reading
and writing the notes in the content directory.

The Linux installer uses systemd to restrict access to the rest of the
host. The service gets a private temporary directory, limited write access,
and restrictions on gaining privileges or loading kernel modules.

## Linux service permissions
{: #systemd-hardening }

The installer adds the following settings to the systemd unit. This
example uses `/srv/site` for the notes.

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
out if your notes live under `/home`, `/root`, or `/run/user`.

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

For a public collection of notes, you may want readers to browse while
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

### Isolate the server with chroot
{: #chroot-install }

The Linux read-only installer limits the files the service can see.
If you use Let’s Encrypt, obtain the certificate before running this
command and replace `example.com` with your domain.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install-readonly.sh | sudo bash -s -- --domain example.com
```

The installer sets up this directory tree.

```text
/srv/demarkus/
  bin/demarkus-server
  content/
  tls/cert.pem
  tls/key.pem
```

The systemd unit sets `RootDirectory` to this tree and `ReadOnlyPaths=/`
to make it read-only for the service.

### Publish from the host
{: #publishing-content-locally }

Use `demarkus-publish` on the host with permission to write to the content
directory. The tool saves versions using the same storage code as the server.

```bash
demarkus-publish -root /srv/demarkus/content -path /index.md -body "# Hello"
```

## Checks on notes
{: #content-checks }

- **Secrets** block a save. The message identifies the rule and line without repeating the secret. You must remove it to continue.
- **Personal data** triggers a warning in personal memory and blocks a save in a team knowledge base by default. For a reviewed false alarm, use `content-check-override: <reason>`.
- **Near-duplicates** prompt you to update the existing note. If the notes serve different purposes, use `near-duplicate-override: <reason>` to keep both.

## Team sign-in and private memory
{: #knowledge-system }

In a [team knowledge base](/knowledge/), people sign in with the
organization’s identity provider using OpenID Connect. The gateway
checks access to each space.

- A space’s `allow` rules determine who can read it. Changes must also fall within the permitted `writeScope` paths.
- Hosted memory gives each person a private space. The server checks access when an agent reads a note, calls a tool, or follows links.
- The library keeps access tokens on the server. The browser receives a session cookie. Requests that change data include protection against cross-site request forgery. The library’s agent can read only what the signed-in reader can access.
- The gateway supports OAuth discovery, dynamic client registration, authorization codes with PKCE, tokens tied to a resource, and rotating refresh tokens.

Anyone who controls the knowledge server process could reach the spaces
and storage buckets its service identity can access.

## Choose an access model
{: #comparison }

| Setup | Who can read | Who can change notes |
|---|---|---|
| [Personal wiki](/scenarios/personal-wiki/) | A local client with your read token | A local client with your publish token |
| [Standalone team server](/scenarios/team/) | Anyone who can reach an open path, or a token holder for a private path | People with tokens for the relevant paths |
| [Read-only server](#read-only-mode-maximum-lockdown) | Readers allowed by your network and read rules | A publisher with direct access to the files on the host |
| [Team knowledge base](/install/stack/) | Signed-in members with access to the space | Members with permission to write to those paths |

## Related

- [Install on Linux](/install/linux/)
- [Set up a public server](/scenarios/public-hub/)
- [Set publishing rules for your team](/knowledge/#policy)
