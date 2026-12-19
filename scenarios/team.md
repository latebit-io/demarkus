---
layout: guide
title: Team server
description: Share a Demarkus server on your network and give each teammate permission to edit the documents they maintain.
permalink: /scenarios/team/
anchor: team-server
heading: Team
accent: server
symbol: team
intro: >-
  On a private network, a team can share one server. Anyone who can reach it can read documents unless you restrict a path. Give each writer a token for the folders they maintain.
---

For separate team spaces, single sign-on, and shared publishing rules,
[host a team knowledge base](/install/stack/).

## Organize your team’s knowledge documents
{: #layout }

Start with the guides and decisions people ask about most often. For
example, give each project a folder and keep team runbooks together.

```text
mark://docs.internal.example.com
├── /runbooks/
├── /decisions/
├── /onboarding/
└── /projects/<name>/
```

## Set up

On your Linux host, use a hostname that Let’s Encrypt can verify. For
an internal name, supply your own certificate with
`--tls-cert /path/cert.pem --tls-key /path/key.pem` in place of `--domain`.
Add `--with-library` if you want a read-only [library](/library/).

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  sudo bash -s -- --domain docs.internal.example.com --root /srv/team-docs
```

## Give teammates access
{: #tokens }

The `publish` permission lets a writer create, update, append to, and
archive documents. A single `*` matches one part of a path. Use `**` to include
all folders below it.

These examples grant different permissions. Use a unique label for
each token so you can identify it in the log.

```bash
# Publish anywhere
sudo demarkus-token generate -label team-lead -paths "/**" -ops publish -tokens /etc/demarkus/tokens.toml

# Publish in one project
sudo demarkus-token generate -label dev-alice -paths "/projects/myproject/**" -ops publish -tokens /etc/demarkus/tokens.toml

# Restrict reads in one folder
sudo demarkus-token generate -label secret-reader -paths "/projects/secret/**" -ops read -tokens /etc/demarkus/tokens.toml

sudo systemctl restart demarkus
```

Give each person their own token privately. They’ll need the value
printed when you created it.

## Edit a runbook and check its history
{: #use }

[Install the client tools](/install/#binaries) on your computer. Use your
server’s address and set `TOKEN` to a token that covers the runbook.

```bash
demarkus-tui mark://docs.internal.example.com/index.md
demarkus edit -auth "$TOKEN" mark://docs.internal.example.com/runbooks/deploy.md
demarkus -X VERSIONS mark://docs.internal.example.com/runbooks/deploy.md
demarkus mark://docs.internal.example.com/runbooks/deploy.md/v3
```

These commands open the index, edit a runbook, list its versions, and
read version 3 if it exists.

For agents, use `demarkus-token join -host <host> -token <token>` to
create a private join URL. In the [memory plugin](/memory/), run
`/soul-join <join-url>`.

## Tips

- Limit each token to the paths its owner needs.
- In the terminal browser, press **d** to see links from the current document, then select one and press **Enter**.
- Archive outdated documents to keep their history. Setting a retention limit can remove older versions.
