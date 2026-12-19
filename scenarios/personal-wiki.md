---
layout: guide
title: Personal wiki
description: Keep a personal wiki on your computer. Write Markdown in your editor, follow links in a terminal, and look up previous versions.
permalink: /scenarios/personal-wiki/
anchor: personal-knowledge-base
heading: Personal
accent: wiki
symbol: book
intro: >-
  Keep your knowledge documents on your computer, with or without an agent. Write in your usual editor, follow links in the terminal, and look back at earlier versions.
---

The [memory plugin](/memory/) sets up a local server for you. Follow
these steps if you want to run a separate wiki.

## Set up

You’ll need the server and client tools for [macOS](/install/macos/) or
[Linux](/install/linux/). This example uses port 6310 so it can run
alongside the default service on port 6309.

Create a folder for the wiki and generate a token for reading and writing.
Keep the token somewhere private. The command shows it only once.

```bash
mkdir -p ~/my-wiki
demarkus-token generate -label my-wiki -paths "/**" -ops read,publish -tokens ~/my-wiki/tokens.toml
```

Start the server and leave this terminal open. The `-listen` option
limits access to this computer.

```bash
demarkus-server -root ~/my-wiki -tokens ~/my-wiki/tokens.toml -listen 127.0.0.1 -port 6310
```

## Write your first knowledge document
{: #write }

Open a second terminal. Set `DEMARKUS_AUTH` to the token you saved.
The `--insecure` flag is for this local server’s self-signed certificate.

```bash
export DEMARKUS_AUTH='<raw-token>'
demarkus edit --insecure mark://127.0.0.1:6310/releases.md
```

Describe your release schedule, then save and close the editor. Next,
create an index that links to your document.

```bash
demarkus --insecure -X PUBLISH -expected-version 0 \
  -body "# My Wiki

- [Release schedule](releases.md)" mark://127.0.0.1:6310/index.md
```

Use `demarkus edit` for future changes so the server can record each
version and its hash.

## Read and review changes
{: #read }

Open the index. Press **Tab** to select the link and **Enter** to follow it.

```bash
demarkus-tui --insecure mark://127.0.0.1:6310/index.md
```

Press **q** to return to your shell, then check the document’s history.

```bash
demarkus --insecure -X VERSIONS mark://127.0.0.1:6310/releases.md
```

[More keyboard shortcuts](/reference/tui-keybindings/) · [Troubleshooting](/troubleshooting/)
