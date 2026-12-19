---
layout: guide
title: "Creating an automated knowledge universe"
description: How an agent on one team finds a decision another team made weeks ago.
date: 2026-04-26
permalink: /blog/creating-an-automated-knowledge-universe/
anchor: creating-an-automated-knowledge-universe
heading: Creating an automated
accent: knowledge universe
art: graph
next_text: From a soul to a knowledge system
next_url: /blog/from-a-soul-to-a-knowledge-system/
intro: >-
  How can an agent on one team find a decision another team made weeks ago? It starts with a link between two knowledge documents.
---

> **October 2026 update.** We’ve since added `WATCH` to the protocol.
> The knowledge server now builds the graph across teams. See the
> [current reference](/reference/) and [knowledge base guide](/knowledge/).

We’re usually pretty good at explaining a decision while we’re making
it. Ask us six months later and we’ll spend half an hour looking for
the conversation.

Maybe we wrote it down. Now we have to remember whether it went in a
README, a ticket, the team wiki, or a chat nobody on the team can find
anymore. And if we do find it, we have one more question. Is that still
what we do?

An AI agent runs into the same problem much sooner. Open a new session
and you may find yourself explaining a decision you made together
yesterday. If the decision came from another team, you might never have
heard about it in the first place.

That’s the problem we set out to solve with Demarkus.

## Record the fix while the details are fresh
{: #let-agents-do-what-they-are-good-at }

Think about the last tricky bug you fixed with an agent. By the time you
had a fix, the agent had seen the symptoms, the things you tried, and the
test that finally passed. That’s a great time to ask it to write down
what mattered.

A week later, the same agent can find that write-up, add what you’ve learned,
and link to the code or decision that changed. The interesting part is
giving it a reliable place to do that across projects and teams.

## What is Demarkus?
{: #what-is-demarkus }

The name comes from “decentralized Markdown for us.” We started with a
simple idea. Give people and agents the same way to read, write, and
connect Markdown documents.

I think of a server as a bookshelf. You can see what’s on it, take down a
document, and put a new edition beside the old one. If you know how to
use one shelf, you know how to use the next.

### Why every version matters
{: #versioning-is-non-negotiable }

Agents get things wrong. So do we. When a document changes, I want to see
what it said yesterday, what changed today, and when the change happened.

Demarkus gives each save a version number and links it to the previous
version with a hash. You can compare an older version with the current one.

### What goes over the wire
{: #the-wire-format }

A request starts with an action and a path, like `FETCH /design.md`.
It can include a YAML block for details such as a version number and a
Markdown body for the document itself. A reply carries the status and, for a
read, the text you asked for.

### The original seven commands
{: #seven-verbs }

The first version of the protocol fit on this list.

```text
FETCH      Read a document
LIST       See what’s in a folder
VERSIONS   Look up a document’s history
PUBLISH    Create or update a document
APPEND     Add text to an existing document
ARCHIVE    Retire a document and keep its history
LOOKUP     Find documents by their metadata
```

Each action had a corresponding tool an agent could call through the
Model Context Protocol (MCP). One extra tool, `mark_graph`, could start
at a document and follow its links to build a map.

### A server you can run on a laptop
{: #lightweight-by-design }

A standalone Demarkus server is a single binary that stores files on
disk. You can start one on your laptop today and run another for your
team when you have something to share.

## How teams organize their knowledge
{: #building-worlds }

We call a collection of knowledge documents a **world**. A compiler team might keep
its design decisions in one world and an API team might keep its
specifications in another. Each team looks after its own documents.

A decision in one world can link directly to a specification in another with a
`mark://` address. That link tells the next reader where the reasoning
came from.

### Finding connections between teams
{: #hubs-connect-worlds }

Suppose the compiler team changes the format it uses to represent a
program. The team that generates machine code needs to know. How does
its agent find that decision if nobody thought to send them the link?

That’s why we added a **hub**. It’s a shared index of documents and the
links between them. In the original design, an agent visited each world
and collected those links. Other agents could search the hub and go
straight to the source.

### Your own project memory
{: #developer-souls }

Some of what you write during a project is useful only to you. Maybe
you’ve just ruled out three approaches to a problem. You want your agent
to remember that tomorrow, even if you’re still a long way from a team
decision.

We call that personal memory a **soul**. You and your agent can work
through an idea over several sessions, then share the part your team
needs when it’s ready.

## How the pieces fit
{: #the-universe-pattern }

Your agent keeps a project journal in your soul. Your team keeps agreed
decisions in its world. A hub helps everyone find the connections between
worlds. We called the whole collection a knowledge universe.

All three use the same protocol. An agent can write up today’s work
while another follows links through last month’s decisions.

## An example from a query engine
{: #in-practice-synapse }

Imagine a company called Synapse building a query engine. Three teams
work on the query planner, the storage engine, and the wire protocol.

The planner team decides which filters it can safely send to the storage
engine. It records the rules for this optimization, called *predicate
pushdown*, and explains which assumptions the planner makes about stored
data.

A few weeks later, the storage team works on a new file format. Its agent
searches the hub for filter rules, finds the planner’s decision,
and reads it. Now the team can check the new format against the planner’s
assumptions before shipping it.

Later, the protocol team changes how a value is encoded. Its decision
links to the planner’s filter rules and the storage team’s file format.
An engineer joining any of the three teams can follow those links to
see why the format looks the way it does.

## Try it yourself
{: #getting-started }

[Install the memory plugin](/install/) and ask your agent to remember one
decision. Open a new chat tomorrow and ask why you made it. You can also
[browse our project history](https://soul.demarkus.io) to see what
months of work look like.

## What I want from the system
{: #the-point }

I want to be able to ask “Why did we do it this way?” and get back the
document we wrote when we still knew the answer. If it came from a
different team, I want to know that too.
