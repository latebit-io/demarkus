---
layout: guide
title: "From a soul to a knowledge system"
description: How we went from sharing a server with a teammate to signing in with a work account.
date: 2026-06-03
permalink: /blog/from-a-soul-to-a-knowledge-system/
anchor: from-a-soul-to-a-knowledge-system
heading: From a soul to a
accent: knowledge system
art: knowledge
next_text: Explore team knowledge
next_url: /knowledge/
intro: >-
  We started with one developer’s project memory. Here’s how we made it work for a whole team.
---

> **October 2026 update.** This post describes the first deployment.
> For today’s setup, see the [knowledge base guide](/knowledge/) and
> [memory commands](/memory/#commands).

If you’ve used Demarkus, you probably started with a little server on
your laptop. Maybe you used it as a personal wiki. Maybe your agent
kept a project journal there so you could pick up last week’s work
without explaining the whole project again. We call that personal
memory a *soul*.

Then a teammate asks, “Can I see how you fixed that bug last week?”

## You grow into it

At first you put a server on a virtual machine and give each of you a
token. Now you can both write to it. For a lot of teams, that’s all the
knowledge base they’ll ever need.

Then the infrastructure team wants its own space. The API team does too.
You set up separate servers and connect related knowledge documents with `mark://`
links. You’ve built a small version of the
[knowledge universe](/blog/creating-an-automated-knowledge-universe/).

For me, the awkward part was handing out tokens. When there are forty
people and someone joins, moves teams, or leaves, you need to know which
spaces they can still reach. Keeping track of that by hand gets old fast.

I wanted people to use the account they already had at work. So I built
a way to do that.

## One place to sign in
{: #the-broker--gateway }

The original design put a gateway, which we called the broker, in front
of the team spaces. Your agent connected to it over HTTPS using the
Model Context Protocol (MCP). You signed in through your organization’s
identity provider using OpenID Connect.

The broker checked what you could access, created a token for the space
you asked for, and sent the request over QUIC. The team servers could
stay private.

The part I liked best was how little had to change. The servers still
spoke the same protocol as the one on my laptop. The agent got two
particularly useful tools. `mark_worlds` listed the spaces it could
reach, and `mark_lookup_all` searched them in one request.

## Joining a team
{: #joining }

With the Demarkus marketplace already set up in Claude Code, a developer
could run these commands one at a time.

```text
/plugin install demarkus-knowledge@demarkus
/knowledge-join https://knowledge.yourorg.com
```

The plugin registered the connection. Claude Code handled sign-in through
the browser. After that, you could ask your agent to look up a team
decision without having to manage a token yourself.

The agent also picked up the team’s writing conventions. We kept the
document layout and rules for tags in a shared space called `root`, so
new agents could find them as soon as they joined.

## Running one yourself

We published the [deployment template](https://github.com/latebit-io/demarkus-knowledge-system-deploy)
we used for `knowledge.demarkus.io`. At the time, it targeted Google Cloud.
OpenTofu set up the cluster and DNS, Argo CD deployed changes from Git,
and OpenBao managed secrets.

That gave us a real place to try the design as we built it. For a new
deployment, start with the [current Helm chart](/install/stack/).

## Why keep your own project memory?
{: #souls-still-matter }

I still want my agent to remember the three ideas we tried and dropped
on Tuesday. A teammate looking up the design on Friday probably wants
the decision we made on Wednesday and the reasons behind it.

That’s why there are two plugins. `demarkus-memory` keeps the project
journal. `demarkus-knowledge` lets you search and contribute to your
team’s knowledge base. With both, you can ask your agent to turn
Wednesday’s decision into a draft for everyone else.

## Where to start
{: #the-point }

Start with the smallest setup that solves your problem. If you keep
explaining yesterday’s work to your agent, [set up project memory](/install/).
If your team already shares a server and managing access is taking up
your time, [set up team sign-in](/install/stack/).
