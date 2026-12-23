# Mazai · AI 马仔

[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

Mazai connects a running local agent on macOS to Feishu. Share a PR review with a colleague, or ask yourself a question and return the quoted reply to the waiting agent. The Go CLI handles recipient lookup and message routing. The optional [Skill](skills/mazai/SKILL.md) teaches agents when to use it.

- `send` delivers a single text message. Ambiguous names require clarification.
- `ask` sends a question only to the locally bound owner. Quote that specific message when replying.
- `wait` resumes waiting for the same request without sending another message.
- `cancel` discards a pending request or an unread reply.

Mazai does not execute incoming text or create or resume agent sessions. Your agent must remain available. Only internal Feishu direct messages are supported today.

## Offline demo

Use macOS and Go 1.23 or later. No Feishu login or third-party Go packages are required for this demo. From the project root, start the foreground service in terminal A.

```sh
go build -o mazai .
./mazai serve
```

In terminal B, run the following command. The explicit demo channel prevents delivery to a live service.

```sh
./mazai ask --via demo --wait 2m "Review complete. Fix the failing test?"
```

In terminal A, type `reply req_... Yes, fix it`, replacing `req_...` with the printed request ID. Terminal B receives JSON with `"demo":true` and `"status":"replied"`. If the command returned `waiting`, use `./mazai wait --via demo req_...` to retrieve the reply. Type `quit` in A to exit.

## Use Feishu

1. Set up lark-cli with a signed-in user and bot in the same app. Enable direct messaging and subscribe to `im.message.receive_v1`. Name lookup needs user search permission. Run `./mazai doctor` for a dry run.
2. Stop the demo and run `./mazai serve --live` in a trusted terminal. Verify the identity before typing `yes`. No manual credentials or configuration file are required.
3. Put the executable on the agent's PATH. Run `mazai session` inside that session. If it prints `default`, start the agent with a unique `MAZAI_SESSION` value. In the service terminal, type `allow SESSION_NAME`, substituting the actual name. Use `revoke SESSION_NAME` to withdraw access.
4. To share a review, explicitly request the recipient and content. For a remote decision, ask your agent to use Mazai and wait for your reply. You can install the [Skill](skills/mazai/SKILL.md) in a supported host.

**Only authorize trusted local agents.** Authorized sessions can send text to colleagues. Other processes running as the same OS user can impersonate a session name. Keep local approvals enabled. Replies may enter a cloud model's context. Restarting the service clears grants and pending messages but keeps the owner binding in `~/.mazai`.

## Development

Run `make check` with Go, Make, Python 3 and a working macOS C toolchain. Tests use simulated Feishu events. See the [user guide](docs/usage.md) and [development guide](docs/development.md) in Chinese. Report security issues privately as described in [SECURITY.md](SECURITY.md).
