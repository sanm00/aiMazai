# 安全说明 · Security

## 私下报告

涉及越权发送、错误交付、凭据暴露或绕过本机授权时，请勿在公开 Issue 或 PR 中粘贴复现细节。优先使用仓库托管平台提供的私密安全报告功能。若该入口尚未启用，可公开请求维护者提供私密联系方式，不要附带漏洞细节。

请通过私密渠道提供版本、影响范围和使用合成数据的最小复现步骤。不要附带真实凭据、完整登录状态、飞书消息、联系人、绑定文件或客户代码。

## 信任边界

- 演示请显式指定 `--via demo`。绑定后 auth、send 和 ask 会按需启动真实服务。真实服务只监听本地 Unix 套接字。运行目录权限为 0700，含绑定的 config.json、旧绑定备份和套接字权限为 0600。任务开始时由 auth 申请本机授权。稳定会话可复用，缺少稳定 ID 时，每次本机批准签发一个限时的多轮对话编号。持有编号且能在同一系统账号调用 CLI 的进程可能冒用该对话。编号可能出现在进程参数、命令历史和宿主工具记录中。请勿分享、外发或跨任务复用，接管时用 `cancel --grant` 结束对话。授权默认 24 小时后失效，仅保存在服务内存，飞书回复不能创建或授权会话。过期会阻止交付未读回复，无法防止同权限进程在有效期内冒用会话。列表仅显示随机授权标识。
- Agent 名称由客户端声明，用于标识来源和区分会话。它不能证明调用者身份。日志会记录该名称，请勿使用敏感值。
- 带编号的 wait 和 cancel 由 CLI 自动使用私有 resume.key 校验，凭证不会传给飞书。不要共享请求编号。同一 macOS 用户下可读该文件或可调用 CLI 且知道请求编号的进程仍可能冒用来源和会话。不同信任域请用独立系统用户隔离。
- 本地会话名用于路由。同一系统账号中的进程可能冒用已授权的会话名。请只在可信的 macOS 用户环境中使用，必要时通过单独系统用户或宿主沙箱隔离。服务端应从可信 PATH 启动。
- 凭据由 lark-cli 管理。Mazai 不把凭据返回给客户端。拥有本机文件访问权或可自由运行 lark-cli 的 Agent 仍可能访问其他资源。不要把 Skill、提示词或进程分离当作系统级隔离。
- 账号绑定后，同一系统用户下可访问 Mazai 的进程都能直接用 send 以你的飞书身份向同事发送正文和文件，服务不自动脱敏。发送前检查内容和接收人。命令行参数可能出现在历史或进程信息中，长文推荐通过 `--stdin` 传递。演示模式会在本机终端打印正文。
- 发送前确认收件人、文件名和全部内容。客户端读取指定普通文件，服务仅接收文件名和字节。文件名和显式路径可能出现在本机进程参数中。马仔不记录文件名和内容，不创建附件临时文件。飞书上传和投递分两步，消息失败时文件可能已经上传。马仔不会撤回文件或自动重发。
- 仅本人在原单聊引用原问题的文本才可交付。回复会进入 Agent 上下文，使用云模型时可能离开本机。Mazai 不执行文本，也无法拦截宿主行为。请保留高风险操作的本地审批。
- 撤销会尝试取消未完成的工作，不能追回已经发出的内容或已交付的回复。切换账号前请退出服务。重新启动会清空会话授权和待处理消息，身份绑定保留。
- `mazai revoke --session 会话名` 撤销交互授权，`mazai revoke --all` 可同时撤销全部授权和等待，`mazai stop` 关闭服务。以上操作都不能禁用后续单向发送。无有效授权且未传 `--grant` 时 ask 仍会向本人发送一次通知，不接收回复。显式使用无效的对话编号会拒绝发送。怀疑发生误用时，请先隔离相关进程或撤销飞书侧访问权限。先核对实际投递结果和应用登录状态，再决定是否重新绑定。

## Private reports

Use the hosting platform's private vulnerability reporting channel if enabled. Otherwise, request a private contact from the maintainer without disclosing details. Include the affected version and a minimal reproduction with synthetic data. Never publish secrets, account identifiers, private source or real messages.

Only run Mazai under a trusted OS account. Session names can be impersonated by other local processes with the same user privileges. After binding, local clients can send unredacted text and files to colleagues as you without a session grant. Revoking ask access or stopping the service does not disable one-way delivery. Keep temporary conversation grants private. A local process with the grant can reuse it until cancellation or expiry. An invalid explicit grant blocks sending. Without a grant or session approval, ask sends a one-way notification to the owner. Replies may enter a remote model's context. Keep host sandboxing and local approval for sensitive operations enabled. Stop the service before switching accounts.
