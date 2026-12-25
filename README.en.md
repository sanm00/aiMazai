# Mazai · AI 马仔

[![GitHub Release](https://img.shields.io/github/v/release/sanm00/aiMazai?logo=github)](https://github.com/sanm00/aiMazai/releases/latest)
[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

Ask Codex to review a PR on your Mac. Read the final answer on Feishu and quote the latest bot message to continue in that same thread. Other agents can send one-way messages and files.

**v1.0.0** · [Releases](https://github.com/sanm00/aiMazai/releases) · [Usage](docs/usage.md) · [Development](docs/development.md)

## Installation

Use macOS. Building from source requires Go 1.23+. Install and sign in to [Lark CLI](https://github.com/larksuite/cli#installation--quick-start) separately. The Feishu bot needs direct messages and the `im.message.receive_v1` event. Directory searches and messages to colleagues and internal groups use your user identity.

For remote conversations, keep the original Codex host running with a compatible local Codex CLI. The queue API is experimental. Tests used CLI 0.180.0. Check that the desktop agent can find all three executables.

Before replacing the CLI, check pending tasks and use the installed CLI to run `mazai stop`. The CLI and service must use the same protocol version. Bindings are read only from `channels` in `~/.mazai/config.json`. Remove unsupported fields such as `timeout` and check the [example](examples/config.example.json).

Download [v1.0.0](https://github.com/sanm00/aiMazai/releases/tag/v1.0.0) for Apple Silicon (`darwin-arm64`) or Intel (`darwin-amd64`). Compare the archive's SHA-256 with `mazai-v1.0.0-SHA256SUMS` before extracting. The packages are not notarized. Install `mazai` on the PATH shared by your shell and agent. From the extracted directory, start at `mazai init` below.

For a source build, start at the first command in the repository root.

```sh
go install -trimpath .
bin=$(go env GOBIN)
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
mazai init
mazai doctor
mkdir -p "$HOME/.agents/skills"
test ! -e "$HOME/.agents/skills/mazai" && cp -R skills/mazai "$HOME/.agents/skills/"
```

The copy command skips existing installations. Review local edits before replacing an existing copy and reload the Skill.

## Use

- In an active Codex turn, use `mazai send --to me --stdin < review.md` for an existing answer. Local approval enables quoted replies before sending the original. The local delivery confirmation stays local. Without an eligible session or approval, delivery stops. Use `--one-way` only when explicitly requested.
- Ask any agent to share a report with a colleague via `mazai send --agent NAME --to NAME --stdin`. Use `--group` for internal groups and `--file` for images or attachments. Body text over 16 KiB is sent as Markdown.
- For two-way messaging, ask Codex to run `mazai connect --agent codex --json` during the task. Approve the current thread on your Mac. Mazai forwards the final answer and accepts quoted replies from the bound owner only. Commands and model calls retain the thread's permissions.
- Mazai disconnects after 30 minutes without a valid reply following each confirmed notification. Set `idle_timeout` in `~/.mazai/config.json` and restart the service to change this. Queued and running tasks do not count toward idle time. The original authorization deadline still applies.
- Use `mazai sessions`, `mazai agents`, `mazai channels`, `mazai logs` and `mazai disconnect --ref REF`. Restarting clears connections. Already queued or running work can outlive the connection.
- For an offline send demo, run `mazai demo`, then `mazai send --via demo --to me --one-way "Hello"` in another terminal. Type `quit` to exit.
