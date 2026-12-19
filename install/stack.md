---
layout: guide
title: Host a team knowledge base
description: Set up team spaces, single sign-on, agent access, and the library on Kubernetes using the Demarkus Helm chart.
permalink: /install/stack/
anchor: install-a-knowledge-system
heading: Host a team
accent: knowledge base
symbol: stack
intro: >-
  Give each team its own space and let people sign in with a work account. The `demarkus-knowledge-system` Helm chart also lets you set up agent access and the [library](/library/) in one file.
---

## What the chart installs
{: #what-runs }

| Component | Role |
|---|---|
| `demarkus-knowledge` | Serves team spaces, handles sign-in, connects agents, and maps the links between knowledge documents |
| `demarkus-library` | Lets people read documents in a browser and optionally ask an AI agent questions |

Each team space, or **world**, keeps its history in a Google Cloud Storage
(GCS) bucket. The first time Demarkus opens an empty bucket, it creates
the space and adds the chart’s initial policy.

Run at least two replicas. They check the stored version before committing
a change. A Kubernetes Lease assigns background work, including the shared
graph, to one replica at a time.

## Prerequisites

- A Kubernetes cluster with workload identity and a GCS bucket for each space
- An OpenID Connect (OIDC) provider and a registered client
- Ingress and TLS for the gateway and the library

## Install

Copy the [example values](https://github.com/latebit-io/demarkus/tree/main/deploy/helm/demarkus-knowledge-system)
into `knowledge-system.yaml`. Add each space once, set the hostnames and
login details, then install the chart.

```bash
helm upgrade --install demarkus oci://ghcr.io/latebit-io/charts/demarkus-knowledge-system \
  --namespace demarkus --create-namespace --values knowledge-system.yaml
```

Publish your [policy, template, and style guide](/knowledge/#policy) to
`mark://root/.well-known/demarkus/`. Agents read these when they join.

Give teammates the [setup instructions for their agent](/knowledge/#join)
and your server address. For example, in Claude Code they can run this
command with your hostname.

```text
/knowledge-join https://knowledge.example.com
```

## Hosted memory

Set `broker.memory.publicURL` to a second hostname and choose who can
use it (`static`, `allowlisted`, or `open`). Demarkus creates a private
space for each person’s project memory on first use. Teammates can
[connect to hosted memory](/memory/#remote-and-hosted-memory) using an
address like `https://memory.example.com/mcp`.

## References

- [Chart settings, rate limits, and availability](https://github.com/latebit-io/demarkus/tree/main/deploy/helm/demarkus-knowledge-server)
- [Example deployment with GKE and GitOps](https://github.com/latebit-io/demarkus-knowledge-system-deploy)
- [Test locally with kind, simulated login, and storage](https://github.com/latebit-io/demarkus/tree/main/deploy/kind)

## Run a single server
{: #smaller }

If one shared space with open reads is enough, run a server and a
read-only library on a Linux host. This setup omits single sign-on.

```bash
curl -fsSL https://raw.githubusercontent.com/latebit-io/demarkus/main/install.sh | \
  sudo bash -s -- --domain docs.example.com --root /srv/site --with-library
```

See the [team server guide](/scenarios/team/) to give each person a token for publishing.
