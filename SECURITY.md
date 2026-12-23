# 安全说明 · Security

## 私下报告

涉及越权发送、错误交付、凭据暴露或绕过本机授权时，请勿在公开 Issue 或 PR 中粘贴复现细节。优先使用仓库托管平台提供的私密安全报告功能。若该入口尚未启用，可公开请求维护者提供私密联系方式，不要附带漏洞细节。

请通过私密渠道提供版本、影响范围和使用合成数据的最小复现步骤。不要附带真实凭据、完整登录状态、飞书消息、联系人、绑定文件或客户代码。

## 信任边界

- 默认离线。真实服务只监听本地 Unix 套接字。运行目录权限为 0700，绑定文件和套接字权限为 0600。授权由服务终端控制，飞书回复不能创建或授权会话。
- 本地会话名用于路由。同一系统账号中的进程可能冒用已授权的会话名。请只在可信的 macOS 用户环境中使用，必要时通过单独系统用户或宿主沙箱隔离。服务端应从可信 PATH 启动。
- 凭据由 lark-cli 管理。Mazai 不把凭据返回给客户端。拥有本机文件访问权或可自由运行 lark-cli 的 Agent 仍可能访问其他资源。不要把 Skill、提示词或进程分离当作系统级隔离。
- 授权允许向同事发送正文，服务不自动脱敏。发送前检查内容和接收人。命令行参数可能出现在历史或进程信息中，长文推荐通过 `--stdin` 传递。演示模式会在本机终端打印正文。
- 仅本人在原单聊引用原问题的文本才可交付。回复会进入 Agent 上下文，使用云模型时可能离开本机。Mazai 不执行文本，也无法拦截宿主行为。请保留高风险操作的本地审批。
- 撤销会尝试取消未完成的工作，不能追回已经发出的内容或已交付的回复。切换账号前请退出服务。重新启动会清空会话授权和待处理消息，身份绑定保留。
- 怀疑发生误用时，在本机输入 `revoke 会话名` 或 `quit`。先核对实际投递结果和应用登录状态，再决定是否重新绑定。

## Private reports

Use the hosting platform's private vulnerability reporting channel if enabled. Otherwise, request a private contact from the maintainer without disclosing details. Include the affected version and a minimal reproduction with synthetic data. Never publish secrets, account identifiers, private source or real messages.

Only run Mazai under a trusted OS account. Session names can be impersonated by other local processes with the same user privileges. Authorized clients can send unredacted text to colleagues. Replies may enter a remote model's context. Keep host sandboxing and local approval for sensitive operations enabled. Stop the service before switching accounts.
