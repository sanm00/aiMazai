# 开发说明

## 项目范围

Go 1.23+ 单二进制。共享 Skill 通过 CLI 调用本机服务。两端原生插件可提前请求本机授权，Codex 接续仍使用本机 App Server。详见[多宿主设计](host-integration.md)。

| 包 | 职责 |
| --- | --- |
| internal/cli | CLI、私有 Unix socket、服务锁、按需启动、本机审批和脱敏日志 |
| internal/bridge | 连接生命周期、本人路由、去重、逐轮投递与通知 |
| internal/agent | 已有会话接口，按会话串行调用 Read、Submit、Withdraw 和 Close |
| internal/agent/codex、plugins/codex | 本地 App Server 标准输入输出 RPC 和 UserPromptSubmit |
| internal/agent/dsh、plugins/dsh | 私有套接字、一次性凭证、DSH 活动会话事件与收件箱 |
| internal/feishu | 身份核对、查人、查群、发送及引用事件解析 |
| internal/settings | 非敏感偏好和账号标识 |

## 接入 Agent

实现 `agent.Adapter` 并注册到 `internal/cli/agents.go`。添加明确的本机会话标识来源。适配器只能打开给定的已有会话，不允许创建、复制或回退至其他会话。没有稳定标识及可关联回执的宿主只能用单向发送。

会话授权保存在 Hub 的 grants 中，绑定当前账号、渠道、Agent、会话和工作目录。只有主动请求才能建立连接。复用时重新核验身份、监听状态、轮次和队列，沿用首次到期时间。回到本地或空闲超时后，只保留授权元数据，释放连接及回执。

每个连接有一个观察协程。Codex 调用 `thread/read` 核对元数据，`thread/turns/list` 取最新两轮，`thread/queue/list` 检查冲突。每两秒观察，收到回复立即复查。用 `thread/queue/add` 提交一次，排队和撤回前核对队列项 ID、客户端消息 ID 和完整纯文本。回执丢失时，仅在队列只有一项且客户端消息 ID 与正文均匹配时尝试撤回。领取后核对紧邻轮次的唯一输入、`userMessage.clientId` 和正文。编辑、替换或追加输入视为本地接管。超过约 30 秒未领取时尝试撤回。

Codex 的中途提问和进度消息也可能带有 `phase=final_answer`。适配器排除 `delivery=async` 或带问题的消息。同轮内，只有与先前异步问题的调用 ID、索引和标题匹配的结构化答复才从任务输入比较中排除。每个问题只匹配一次，无法匹配的输入仍按本地接管处理。

跨进程读取可能暂时显示 interrupted。只在同轮 completed 后重新核对最终回答，优先使用 `final_answer`。当前 Codex 接口允许 `phase` 为空。缺少明确的最终回答标记时，仅在已完成轮次的末项是未标记的助手消息时使用其正文。队列接口仍属实验性。若读取失败、回执不匹配或投递不确定，关闭连接，不重发。消息去重以单次连接为范围，授权和回执不落盘，服务重启后不接受旧引用。

## 接入 IM

实现 `bridge.Channel` 与 CLI 账号适配器，在 `internal/cli/setup.go` 注册。按能力提供 FileSender、GroupChannel、IdentityVerifier 和 Subscriber。可回复的消息必须返回真实的消息 ID 与会话 ID。订阅只接收可核实的本人原始引用事件。一个运行中的服务绑定一个账号。

## 验证

```sh
make fmt
make check
make dist VERSION=v1.3.0
```

发行版 CLI 内嵌共享 Skill、安装脚本、Codex 本地市场（含隐藏目录）和随包提供的 DSH .tgz。可运行 `python3 tests/unified-install.py 解压目录`，隔离验证双击入口、单独复制 CLI、重复初始化和宿主选择。

构建发行包和从源码安装 DSH 插件时使用 `npm pack --offline --ignore-scripts`。打包文件由 `plugins/dsh/package.json` 的 `files` 控制。正式版本号须与 Codex、DSH 插件及共享 Skill 的版本一致。发行版将压缩包解到本机目录后通过 Desktop 自带的插件管理器登记目录，无需额外安装 npm。更新 Codex 插件版本后，宿主可能要求重新审核 Hook。

插件单元测试使用 Node.js 20+ 内置测试运行器，无需安装 npm 依赖。安装了 DSH Desktop 时，Go 集成测试还会在临时 HOME 中安装本地压缩包，加载其原生引擎、模拟模型和飞书，验证中途确认、并发会话、原文发送、连续引用、接管和停止。没有桌面端时跳过该项。修改插件后请用 `go test -count=1 ./internal/bridge -run TestNativeDSH` 避免 Go 测试缓存。另用 `sh tests/dsh-install.sh` 隔离测试安装和卸载。

其他测试使用合成消息、假 lark-cli 和模拟 RPC。覆盖会话隔离、审批、授权失效、本地接管、排队撤回、文件上传及账户漂移。手动联调只用专门的本地测试会话。先核实原线程 ID，首轮设置随机标记，再让第二轮仅提供后缀，确认回答包含两者且没有产生新线程。不要将真实凭据、私有会话或日志提交到仓库。
