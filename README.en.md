# Mazai · AI 马仔

[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

Mazai connects a running local agent on macOS to Feishu. Share a PR review with a colleague, or ask yourself a question and return the quoted reply to the waiting agent. The Go CLI handles recipient lookup and message routing. The optional [Skill](skills/mazai/SKILL.md) defaults to `ask` for notifications to you. Reply by quoting the message in Feishu. Notifications to colleagues and explicit one-way requests use `send`.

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

In terminal A, type `reply req_... Yes, fix it`, replacing `req_...` with the printed request ID. Terminal B receives JSON with `"demo":true` and `"status":"replied"`. If the command returned `waiting`, reconnect within 30 seconds using `./mazai wait --via demo req_...` to retrieve the reply. Type `quit` in A to exit.

## Use Feishu

1. Exit the demo or an older foreground service with `quit`. Sign in with lark-cli and configure bot direct messages and the message event subscription.
2. Run `make install` and put `mazai` on the agent's PATH. Run `mazai init` once in a local terminal to confirm your app and account. Existing bindings still work.
3. Copy the [Skill](skills/mazai/SKILL.md) into your agent's skills directory to use natural language. No hook is required.

By default, the CLI stays connected until a reply, cancellation or expiry. Ctrl+C requests immediate cancellation. After an unexpected disconnect or the end of a `--wait` segment, resume with `mazai wait req_...` within 30 seconds. Otherwise the service cancels the request and discards unread replies. The Skill cancels when it receives local input. The optional [Codex hook](examples/hooks.example.json) helps if the host keeps the CLI running and queues local input.

Both `send` and `ask` start the background service on demand. **Sending requires no session approval.** Only the bound owner can receive an `ask`. Use `send` for colleagues. Codex supplies its thread ID automatically. A stable session needs approval once. Hosts without an ID can ask with separate approval for every request. No environment variable is required. Denial or a 60-second timeout prevents delivery.

Use `mazai status` to check approval, `mazai cancel req_...` to discard a specific pending question, or `mazai revoke` to withdraw the session's grant. `mazai stop` clears all in-memory grants and pending requests. The account binding survives.

**Use a trusted OS account.** After binding, other processes running as you can send text and impersonate session names. Keep local approvals for sensitive operations enabled. Replies may enter a cloud model's context.

## Service logs and concurrent requests

Each question gets an independent ID, even within one session. Use `mazai wait req_...` to resume it. Codex is detected automatically. Other hosts can pass a label such as `--agent cursor` after the subcommand. Repeat that label on wait and cancel. Keep IDs local. Hosts sharing a macOS user are in the same trust boundary.

Run `mazai logs` for the latest 50 lines or `mazai logs -n 100 -f` to follow events. Logs include the agent label (or `unknown`), operation, state and a short reference. They omit bodies, recipients, full request IDs and credentials.

## Development

Run `make check` with Go, Make, Python 3 and a working macOS C toolchain. Tests use simulated Feishu events. See the [user guide](docs/usage.md) and [development guide](docs/development.md) in Chinese. Report security issues privately as described in [SECURITY.md](SECURITY.md).
