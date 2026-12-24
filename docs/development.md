# 开发与打包

[首页](../README.md) · [贡献指南](../CONTRIBUTING.md)

## 项目范围

本仓库只维护通用版。各 Agent 通过同一套 CLI、本地服务和可选的共享 Skill 收发消息。原会话用 `ask` / `wait` 领取回复。新增 IM 渠道继续使用本仓库的适配器接口。

宿主原生插件和依赖宿主 API 的非阻塞会话接续在独立项目中开发、测试和发布。现有的会话标识识别和可选取消 Hook 仅辅助 CLI 定位或取消等待，通用流程无需安装插件。

## 代码结构

| 路径 | 职责 |
| --- | --- |
| `main.go` | 根命令入口、信号与进程退出码 |
| `internal/cli/` | 参数、初始化、本地弹窗与后台启动、本地客户端与服务 |
| `internal/bridge/` | 消息接口、会话授权、请求状态、去重和离线渠道 |
| `internal/settings/` | 统一配置、旧绑定迁移及私有文件原子写入 |
| `internal/feishu/` | lark-cli 调用、身份识别、查人及事件解析 |
| `skills/mazai/` | 可选的 Agent 使用说明与展示信息 |
| `examples/` | 无凭据的配置和 Hook 示例 |
| `tests/` | 模拟 CLI 的多进程测试 |

单个服务进程处理一个渠道账号。客户端通过 Unix 套接字请求服务，Agent 无需读取渠道配置。auth、send 和未带临时对话编号的 ask 在服务离线时通过 start.lock 串行启动后台实例。serve.lock 保护服务整个生命周期。客户端只探测状态，投递断线不重发。send 无需订阅。演示模式直接从本机终端接收模拟事件。

增加 IM 时在 `internal/cli/setup.go` 的 adapters 注册能力、离线绑定检查与账号发现，实现 account 接口。列表查询只读取本机元数据，避免初始化真实客户端。Hub 仅处理一个账号，暂不支持同时监听多个 IM。

文件为可选能力。实现 `bridge.FileSender`，在适配器中声明 `file` 和大小上限。客户端读取原文件或将长正文封装成 `message.md`，通过本机 Unix 套接字的 `/file` 路径传递有长度限制的二进制正文和请求元数据。服务不按客户端传入的路径读盘。飞书适配器先确认收件人，再根据文件头选择图片或附件接口，通过标准输入上传，重新校验账号后用对应的 `image_key` 或 `file_key` 发消息。图片消息确认后在回执中设置 `Image`。文件和提问提示使用独立幂等键，只有提示的消息编号参与匹配。

## 通用交互设计

参考 DeepSeek Harness 的 [飞书连接器](https://github.com/deepseek-ai/deepseek-harness/tree/master/packages/connector/feishu) 和 [通用 IM 模块](https://github.com/deepseek-ai/deepseek-harness/tree/master/packages/experimental/im)。前者复用官方 CLI 和已有账号，后者将消息接收、去重、发送回执与会话处理分开。马仔的渠道适配器只负责平台能力。授权、引用匹配、去重、等待和交付由通用层处理，Skill 负责当前会话中的展示和接管。

`outbound.go` 记录发送结果，`pending.go` 管理回复和一次性交付。适配器确认发送时需返回消息与聊天编号。无法确认是否发出时返回 `SEND_UNCONFIRMED`，禁止自动重试。若文件已发、文字提示未确认，返回 `delivery: partial` 和 `file_sent: true`。通用版只在内存中保留交互状态，服务不创建或唤醒 Agent 会话。

## 一次 ask 的生命周期

任务开始时，auth 在锁外调用本机弹窗并等待共享订阅就绪。稳定会话按 Agent 和会话名复用授权。无稳定标识时，`authorize_conversation` 签发限本次任务的随机编号。服务按 Agent 和编号隔离临时对话，校验接续时将编号纳入本地证明。两类授权均按 `authorization_ttl` 到期，默认 24 小时。临时对话通过 `ask_conversation` 提问，旧服务不支持该操作。每个请求在创建时固定截止时间。接收事件和交付前都检查是否到期。

1. ask 在锁内校验授权并登记独立请求。显式凭证失效或同一临时对话已有等待时拒绝发送。未传凭证且没有有效授权时只通知本人。
2. 渠道发送问题并返回消息与单聊标识。每个发送中的请求按消息编号去重，最多暂存 32 个通过基础校验的不同候选事件，回执到达后仅匹配本请求的聊天与父消息，其他候选立即丢弃。
3. 核对所有者、会话和父消息，按消息 ID 去重。匹配的第一条回复进入 replied，并唤醒等待者。
4. 交付前重新检查账号和状态，允许本地取消。仅一个等待者取走正文，状态随即变成 consumed。普通回复保留临时授权，Skill 处理后再次 ask。明确的结束指令返回 `ended: true` 并关闭临时授权。

ask 返回编号时开启 30 秒接续窗口。默认 CLI 立即用同一编号发起阻塞 wait，由 HTTP 请求上下文感知 Unix 套接字断开。每个请求统计活跃的阻塞等待者，最后一个离开时才重新计时。`status req_...` 通过独立的 `request_status` 操作校验接续凭证，只返回进度，已缓存的回复标为 `reply_ready`。`wait --wait 0` 可领取正文。两者都不延长窗口。接续、取消或消费会停止旧计时器。定时回调和读取路径都在锁内校验当前截止时间，防止旧回调取消已经重新连接的请求。

窗口结束仍未接续时，服务取消请求并清空未交付的回复。请求过期或取消后，迟到的回复无效。重启清空所有等待和授权。服务不会自动重放请求。

## 新增 IM 渠道

先决定适配器能支持哪些动作，再按能力接入。

1. 在 `internal/<channel>/` 实现 bridge.Channel。将查人和重名处理放在适配器里。发送返回渠道回执，无法确认投递结果时不要自动重发。
2. 实现 `internal/cli/setup.go` 的 account 接口，在 adapters 注册名称、能力、本地绑定检查和连接入口。绑定检查只能读本地记录，不能登录或发送消息。只有订阅就绪时才标记 listening。绑定、诊断和身份变化处理属于渠道。返回给客户端的错误中不得包含原始凭据、通讯录或 CLI 日志。
3. 能稳定关联原消息、发件人和会话时再实现 bridge.Subscriber。订阅确认后调用 ready 一次，收到回复后交给 receive。订阅结束应返回可诊断的错误。只发送的渠道省略此接口，ask 会返回 ASK_UNSUPPORTED。
4. 补充不依赖真实账号的测试，覆盖身份变化、错误发件人、重复投递、撤销、超时和乱序回执。同步更新配置校验、文档与 Skill 中受影响的用法。

## 本地检查

在源码根目录运行。Go 运行时无第三方依赖。竞态检测需要 macOS C 工具链，端到端测试需要 Python 3、伪终端以及 Unix 套接字权限。

| 目标 | 用途 |
| --- | --- |
| `make build` | 在根目录生成 mazai |
| `make install` | 用 go install 安装到本机 Go 二进制目录 |
| `make fmt` | 用 gofmt 整理源码 |
| `make test` | 执行带有竞态检测的 Go 测试 |
| `make smoke` | 编译并跑临时 HOME 下的端到端测试 |
| `make check` | 格式检查、go vet、竞态检测和端到端测试 |
| `make dist` | 生成两种 macOS 架构的离线包和校验文件 |

托管在 GitHub 时，CI 通过 macOS runner 对 Go 1.23 和当前稳定版执行相同检查。无需飞书凭据。其他平台可直接调用 make check。

## 构建分发包

```sh
make check
make dist
(cd dist && shasum -a 256 -c mazai-dev-SHA256SUMS)
```

默认版本是 dev。制作候选版本时使用 `make dist VERSION=vX.Y.Z` 并替换成实际版本号，核对 `./mazai --version`、CHANGELOG 和对应校验文件。打包脚本只收录二进制、许可证、go.mod、文档、Skill 和示例。arm64 面向 Apple Silicon，amd64 面向 Intel。跨架构编译不代表已在两种实体机器上运行验证。

本地打包不会创建 Git 标签、上传制品、使用开发者证书签名或提交 Apple 公证。对外发布前由维护者检查打包内容、来源、签名与实际运行结果。

## 发布正式版本

先更新 CHANGELOG，增加形如 `## vX.Y.Z (YYYY-MM-DD)` 的版本标题与发布说明。推送正式版本标签 `vX.Y.Z` 会触发发布工作流。工作流在 Linux 上验证标签与发布说明、运行 Go 检查、交叉编译两个 macOS 包并校验 SHA-256，再创建 GitHub Release。普通分支、预发布标签和 PR 不触发自动发布。macOS 实机测试单独运行。
