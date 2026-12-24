# Mazai · AI 马仔

[![GitHub Release](https://img.shields.io/github/v/release/sanm00/aiMazai?logo=github)](https://github.com/sanm00/aiMazai/releases/latest)
[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

Mazai connects a running agent on your Mac to Feishu. Ask the agent to review a pull request, read the result on your phone, then reply to the bot’s message to continue the same task. You can also send the review directly to a colleague.

**[Download for macOS](https://github.com/sanm00/aiMazai/releases/latest)** · [Install](#install-the-release) · [Connect Feishu](#connect-feishu) · [Offline demo](#offline-demo) · [Build from source](#build-from-source)

## Prerequisites

| Use case | What you need |
| --- | --- |
| Install the release or try the offline demo | An Apple Silicon or Intel Mac. No Go, Git or Feishu account required |
| Send or receive Feishu messages | **Install [Lark CLI (`lark-cli`)](https://github.com/larksuite/cli#installation--quick-start) separately and sign in.** Mazai was tested with version 1.0.101 |
| Continue a task from your phone | A bot with direct messaging permissions and the `im.message.receive_v1` event subscription. Keep the local agent running and able to invoke `mazai` |
| Message a colleague by name or work email | Mazai searches and sends as you. Grant directory search and user messaging permissions. Messages to yourself come from the bot |

Mazai v0.3.0 supports direct text and file messages within your organization and accepts text replies. It does not create or wake agent sessions or execute incoming messages.

## Install the release

Download **one archive** for your Mac and the [SHA-256 checksums](https://github.com/sanm00/aiMazai/releases/download/v0.3.0/mazai-v0.3.0-SHA256SUMS) into the same folder. You can check your chip under Apple menu → About This Mac.

| Chip | v0.3.0 download |
| --- | --- |
| Apple Silicon (M series) | [mazai-v0.3.0-darwin-arm64.tar.gz](https://github.com/sanm00/aiMazai/releases/download/v0.3.0/mazai-v0.3.0-darwin-arm64.tar.gz) |
| Intel | [mazai-v0.3.0-darwin-amd64.tar.gz](https://github.com/sanm00/aiMazai/releases/download/v0.3.0/mazai-v0.3.0-darwin-amd64.tar.gz) |

Open a terminal in that folder. The commands select the archive for the terminal’s architecture, verify it and install Mazai in `~/.local/bin`. Use a native terminal on Apple Silicon. The v0.3.0 binaries have no Apple Developer ID signature or Apple notarization.

```sh
(
  set -eu
  arch=$(uname -m)
  if [ "$arch" = x86_64 ]; then arch=amd64; fi
  pkg="mazai-v0.3.0-darwin-$arch"
  awk -v file="$pkg.tar.gz" '$2 == file' mazai-v0.3.0-SHA256SUMS | shasum -a 256 -c -
  tar -xzf "$pkg.tar.gz"
  mkdir -p "$HOME/.local/bin"
  install -m 755 "$pkg/mazai" "$HOME/.local/bin/mazai"
)
```

After the checksum reports `OK` and installation succeeds, check the path and version. You should see `mazai v0.3.0`.

```sh
export PATH="$HOME/.local/bin:$PATH"
command -v mazai
mazai --version
```

The export applies to the current terminal. For zsh, add the export line to `~/.zshrc` to keep it for new shells. If you use a desktop agent, check that it can find both `mazai` and `lark-cli`. To try Mazai without signing in, jump to the [offline demo](#offline-demo).

## Connect Feishu

1. Follow the [official Lark CLI guide](https://github.com/larksuite/cli#installation--quick-start) to install, configure and sign in. Reuse an existing setup if available. Let Lark CLI manage credentials. Keep secrets out of chat and Mazai configuration files.
2. Exit any foreground demo with `quit`. For the first binding, run these commands in a local terminal. Verify the app and account before typing `yes`.

   ```sh
   lark-cli --version
   mazai init
   ```

3. `init` runs preflight checks. If already bound, run `mazai doctor` to check the account and prerequisites for search, sending and subscriptions. These checks do not deliver messages or guarantee delivery.

### Connect your agent

> **Upgrading from earlier versions** Let pending requests finish, then run `mazai stop`. Replace the previous CLI and Skill with the v0.3.0 copies and reload the Skill. Your account stays bound. The service starts on demand.

The archive includes the [Mazai Skill](skills/mazai/SKILL.md). For Codex, run these commands from the **extracted folder** or the repository root, then reload the Skill. Existing copies are skipped. Review and update them separately when upgrading.

```sh
mkdir -p "$HOME/.agents/skills"
test ! -e "$HOME/.agents/skills/mazai" && cp -R skills/mazai "$HOME/.agents/skills/"
```

| Ask your agent | What happens |
| --- | --- |
| “Tell me on Feishu when you finish” | Approve on your Mac before work begins. When the result arrives, select **Reply** on the original message |
| “Notify me, no need to wait” | `send --to me` sends a one-way update |
| “Send this review to Sam” | `send` looks up the recipient and asks for clarification on ambiguous names |
| “I’m back at my desk” | When the Skill receives local input, it cancels the corresponding wait. A [Codex hook](examples/hooks.example.json) is optional |

**In development for v0.4.0** — The Skill continues the conversation with the owner by default. Reply to the latest question or send `/stop` as a reply to finish. Agents without a stable session ID reuse a temporary grant for this conversation. Messages to colleagues are always one-way. Update the CLI, service and Skill together.

### Use the CLI directly

The examples below use v0.3.0. Keep the CLI and Skill versions in sync.

To continue the task from your phone, run this command in the same Codex session before starting work. It requests local approval without sending anything.

```sh
mazai auth --agent codex --via feishu --json
```

Wait for `authorized` before leaving your Mac. If the result contains a `grant_id`, pass its value to `ask` with `--grant`. Skip approval for one-way messages.

**These examples send real messages.** Run only the one you intend to send when the work is done. Replace `codex` with the calling agent’s label.

```sh
mazai ask --agent codex --via feishu "Review complete."
mazai send --agent codex --via feishu --to me "Review complete. No reply needed."
mazai send --agent codex --via feishu --to Sam --stdin < review.txt
```

**Files and long messages** require matching CLI, service and Skill versions and file upload permission for the Feishu app. Use `mazai send --to Sam --file review.pdf` to send an attachment with its original name. The same flag automatically sends eligible PNG, JPEG, GIF, WebP, BMP and ICO files up to 10 MB as inline images. Confirmed inline deliveries include `image_sent: true` alongside `file_sent: true`. UTF-8 bodies over 16 KiB are automatically sent unchanged as `message.md`. The current maximum is 30 MB. For an authorized `ask --file review.md`, reply to the separate text prompt. A result with `file_sent: true` confirms file delivery even if the prompt failed. Never resend automatically.

- `auth`, `send` and `ask` start the background service on demand. The Skill chooses a command based on your intent. A direct `send --to me` always delivers a one-way notification.
- `ask` only contacts the bound owner and rejects `--to` and `--department`. Only `auth` requests approval. Stable sessions reuse it. In v0.3.0, other agents receive a single-use ID per task. In the development build, pass the same `--grant` to each `ask`, `wait`, `status` and `cancel` within one conversation. No `MAZAI_SESSION` is needed.
- **Completion never prompts for approval.** With no `--grant` and no active approval, `ask` sends a one-way notification or the file alone. It returns `sent` with `notification_only: true`. Do not resend.
- Each question has a separate ID. After a disconnect or a timed wait segment, resume within 30 seconds with `mazai wait --agent codex req_...`. To cancel one question, use `mazai cancel --agent codex req_...`. Substitute the actual ID and retain the agent and session identifiers.
- Use **Reply** on the original bot message in the same direct chat. A new standalone message will not reach the waiting agent.

**[Security](SECURITY.md)** After binding, processes running as your macOS user can send messages or impersonate agent and session labels. Replies may enter a cloud model’s context. Keep local approval for sensitive actions enabled.

## Offline demo

Open two terminals with `mazai` on the PATH. Demo and live services cannot run simultaneously. If a service is running, finish any pending requests before running `mazai stop`.

In **terminal A**, start the demo and leave it running.

```sh
mazai demo
```

In **terminal B**, ask a simulated question. The explicit `--via demo` prevents sending it to Feishu.

```sh
mazai ask --json --agent terminal --via demo --wait 2m "Review complete. Fix the failing test?"
```

In **terminal A**, replace `req_...` with the displayed ID and enter the full line.

```text
reply req_... Yes, fix it
```

Terminal B prints JSON containing `"demo":true`, `"status":"replied"` and `"content":"Yes, fix it"`. Enter `quit` in A to exit. Use sample data because the demo prints message bodies.

## Service and logs

**In development for v0.4.0** — Run `mazai status --agent cursor req_...` in the original session to check a question without claiming its reply. Use the original agent and request ID. This command requires a matching development build of the CLI and service.

Before upgrading, let pending requests finish, run `mazai stop`, and update the CLI and Skill together.

```sh
mazai channels
mazai sessions
```

Both accept `--json` and work without starting the service or sending messages. In `channels`, `idle` means a local binding exists and `listening` means the subscription is ready. Check the current login with `mazai doctor --via feishu`.

Run `mazai init` to create `~/.mazai/config.json` and migrate the previous binding. Use `mazai config` to inspect masked settings. The CLI prints readable results in a terminal and JSON when piped. Agents should pass `--json` explicitly and use `--stdin` for message bodies. Feishu is currently the only IM. Use `--via feishu` for a single request.

Approval lasts **24 hours** by default. Set `authorization_ttl` in the [configuration file](examples/config.example.json) to change it. Regular use never extends approval. A reply must be delivered before both the request and the approval expire.

| Command | Purpose |
| --- | --- |
| `mazai channels add feishu` | Add or rebind Feishu |
| `mazai channels set-default feishu` | Set the default channel |
| `mazai channels remove feishu` | Remove the local binding |
| `mazai revoke --ref abc123` | Revoke by unique prefix from sessions |
| `mazai logs --agent codex` | Filter events by agent |
| `mazai auth --agent codex` | Request or reuse approval before starting a task |
| `mazai status --agent codex` | Check current approval, expiry time and remaining seconds |
| `mazai auth --agent codex --renew` | Confirm renewal on your Mac. Existing requests keep their original deadlines |
| `mazai revoke --all` | Revoke all approvals and cancel pending requests |
| `mazai logs` / `mazai logs -n 100` | Show the last 50 lines or a specified count |
| `mazai logs -f` | Follow new service events |
| `mazai revoke --agent codex` | Revoke approval and cancel pending requests for the current stable session |
| `mazai stop` | Clear pending requests and grants, retaining the account binding |

Local data lives in `~/.mazai/`. Logs include the agent label, operation, result and a short reference. Feishu failures can include an API code, a sanitized description, a trace ID and the reason a receipt could not be verified. Logs omit bodies, recipients, full local request IDs and credentials. The Skill must pass `--agent`. Unrecognized direct CLI callers appear as `unknown`. See the [user guide in Chinese](docs/usage.md).

## Build from source

For a source build, install Git and Go 1.23 or newer, then run these commands.

```sh
git clone https://github.com/sanm00/aiMazai.git
cd aiMazai
go install .
gobin="$(go env GOBIN)"
export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
mazai --version
```

From the repository root, `make install` runs `go install -trimpath .`. Local builds report `mazai dev` by default. The module name is `mazai`, so remote `go install …@latest` using the GitHub repository path is unsupported. For a versioned binary, [install the release](#install-the-release).

Run `make check` with Make, Python 3 and the macOS C toolchain. Tests simulate Feishu. [Development guide](docs/development.md) · [Changelog](CHANGELOG.md) · [MIT license](LICENSE)
