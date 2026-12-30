# Mazai · AI 马仔

[![GitHub Release](https://img.shields.io/github/v/release/sanm00/aiMazai?logo=github)](https://github.com/sanm00/aiMazai/releases/latest)
[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

Ask Codex or DeepSeek Harness (DSH) to review a PR on your Mac. Read the final answer on Feishu and quote the latest bot message to continue in that same thread. Other agents can send one-way messages and files.

**v1.3.0** · [Releases](https://github.com/sanm00/aiMazai/releases) · [Usage](docs/usage.md) · [Development](docs/development.md)

## Installation

Download the [macOS release](https://github.com/sanm00/aiMazai/releases) for Apple Silicon or Intel, verify its SHA-256 and extract it. Releases are not notarized. Double-click **安装马仔.command** to install the CLI and check core dependencies. Select Codex (1), DSH (2), both (3), or press Enter to skip host installation. Before selecting DeepSeek Harness, launch Desktop once and quit it. You can bind Feishu after making a selection.

The installer uses an existing user-owned CLI path or `~/.local/bin/mazai`. If necessary, add `~/.local/bin` to PATH. During Feishu setup, the [Feishu CLI](https://github.com/larksuite/cli) is reused from PATH or downloaded into `~/.mazai/bin` with a pinned SHA-256. Codex and DSH themselves are separate prerequisites.

Run `mazai init` to prepare the local data directory. List available channels with `mazai channels` and check host readiness with `mazai agents`. Choose `mazai agents init codex`, `mazai agents init dsh` or `mazai agents init codex dsh` to install the shared Skill and the selected native plugins. Run `mazai channels init feishu` to install the Feishu CLI if needed, sign in, bind your account and run permission checks. Existing bindings are reused. Restart the selected host. Stop active tasks and run `mazai stop` before upgrading. Changed Skill files are backed up under `~/.mazai`. To uninstall only the DSH plugin, quit DSH and run `sh scripts/install-dsh.sh remove` from the release folder.

Both plugins register from local directories under `~/.mazai/plugins/`. If `mazai agents` reports `review_required`, review Mazai’s `UserPromptSubmit` in Codex with `/hooks` or Settings → Hooks. Codex can require a new review after a plugin change. On explicit takeover or completion requests such as “由马仔接管”, the plugin can open the usual Mac approval dialog as soon as the prompt arrives. The Skill still runs `mazai connect` to verify the current session and input. If early prompting is unavailable, the usual connection flow still applies.

Source builds require Go 1.23+ and npm for packaging the DSH plugin. Run `go install -trimpath .` with the Go binary directory on PATH, then `mazai init`.

## Use

- In an active Codex or DSH turn, use `mazai send --to me --stdin < review.md` for an existing answer. Local approval enables quoted replies before sending the original. The local delivery confirmation stays local. Without an eligible session or approval, delivery stops. Use `--one-way` only when explicitly requested.
- Ask any agent to share a report with a colleague via `mazai send --agent NAME --to NAME --stdin`. Use `--group` for internal groups and `--file` for images or attachments. Feishu renders common Markdown formatting in rich-text posts. Plain messages stay in text format. Bodies over 16 KiB are sent as a `message.md` attachment.
- Mention group members with `mazai send --group "Team" --at "Alex" --at "Sam" "Build complete"`. Use exact member names or Feishu `open_id` values. Mentions require group member read access and a text or Markdown body up to 16 KiB. If any member is missing or ambiguous, the message stays unsent.
- For two-way messaging, ask the agent to run `mazai connect --json` during the task. Approve the current thread on your Mac. Mazai forwards the final answer and accepts quoted replies from the bound owner only. Commands and model calls retain the thread's permissions.
- Approval lasts 24 hours by default for the same session and working directory. Local input stops forwarding. A new explicit request can reuse approval without extending it. Use `mazai disconnect` to revoke it. Restarting the service clears all approvals.
- Mazai disconnects after 30 minutes without a valid reply following each confirmed notification. Set `idle_timeout` in `~/.mazai/config.json` and restart the service to change this. Queued and running tasks do not count toward idle time. The original authorization deadline still applies.
- Use `mazai sessions`, `mazai agents`, `mazai channels`, `mazai logs` and `mazai disconnect --ref REF`. Restarting clears connections. Already queued or running work can outlive the connection.
- For an offline send demo, run `mazai demo`, then `mazai send --via demo --to me --one-way "Hello"` in another terminal. Type `quit` to exit.
