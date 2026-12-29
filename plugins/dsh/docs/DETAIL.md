# mazai

In a local DeepSeek Harness Desktop session, ask “Review these changes and notify me through Mazai when done.” On first use, check the session and working directory before approving the connection on your Mac.

- Answer questions on the host's question cards. Mazai waits for the task to finish before sending the final answer to your private Feishu chat.
- Quote the latest notification and reply “Fix the first issue” to continue in the original session. Tool approvals still apply.
- Quote the notification and reply `/stop` to revoke access. Stop running work in Desktop.

## Requirements

Use macOS with the Mazai CLI, shared Skill and Mazai's existing Feishu binding. No separate Feishu login is needed for the plugin. Keep Desktop running and check readiness with `mazai agents`.

Local tasks require an explicit notification request. Final answers can include code and file paths. Keep sensitive tasks disconnected.
