# Contributing

## AI use

AI-written code is welcome: this project is built with agents too. Say so in
the pull request description: which tool wrote the change, and whether a person
reviewed it before you opened it.

Whoever opens the pull request answers for the code and its review.

## Before you open a pull request

- Run `bash pre-commit.sh` from the repository root and fix what it reports. It
  needs Go 1.27+ and [golangci-lint](https://golangci-lint.run/welcome/install/).
  Without Node 24+, some plugin checks are skipped and run in CI only.
- Follow [AGENTS.md](AGENTS.md). Its code, comment and commit message rules
  apply to people and agents alike.
- Say in the description what the change leaves out. Write `Fixes #123` only
  when it covers the whole issue, otherwise `Refs #123`.
