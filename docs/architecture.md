# 架构与协议

当前协议基线：2026-10-25。目标见 [project-goals.md](project-goals.md)，关系和命名见 [session-model.md](session-model.md)，Windows 生命周期见 [windows-service-msi.md](windows-service-msi.md)，139 Codex 多账号见 [codex-account-management.md](codex-account-management.md)。开发直接在 `main`。

## 连接与执行

```mermaid
sequenceDiagram
    participant W as 网页
    participant S as 139 服务器
    participant A as 客户端 daemon
    participant C as Codex / Qoder / AGY CLI
    A->>S: 已绑定设备凭证 + 持久 WebSocket
    A->>S: 20 秒心跳 + 项目目录
    W->>S: Cookie + 同源校验，选择客户端/项目
    S->>A: open，服务端生成 peerId 与相对租约
    A->>S: ready
    W->>S: request
    S->>A: 固定路由转发 request
    A->>C: 本机权限校验，固定参数 + stdin 提示词
    C-->>A: JSONL 输出
    A-->>S: event / chunk
    S-->>W: event / chunk
```

客户端 `/api/agent/connect?id=…&transport=relay-v1` 使用独立 Bearer 凭证；网页 `/api/agents/{id}/connect` 使用账号登录态和同源检查，支持 `/agents` 子路径。20 秒心跳、65 秒无响应断开，客户端持续退避重连。旧客户端返回 426，服务器/网页/安装包需一起升级。没有 WebRTC、P2P 或 STUN/TURN 回退，不需要客户端开放入站端口。

服务器覆盖所有路由 ID，只转发当前设备的对应连接；单设备最多 8 个网页/工具连接，网页最长相对租约 30 分钟。请求限 64 KiB、中转帧限 256 KiB；每个连接的客户端有界有序队列 16 项，心跳与业务处理分离。网络写超时 10 秒。大结果超过 48 KiB 分成 16 KiB base64 `chunk`，最后 `result:{chunked:true}`；网页合并上限 32 MiB。

网页通过 `tasks.run` 提交现有会话的一轮任务，客户端先持久接收再确认；执行由 daemon 管理，切换会话、项目、设备、关闭网页或中转租约到期不取消已接收任务。返回时按序号加载客户端历史和任务状态，可用 `tasks.cancel` 单独取消。同一客户端不同会话并发，同一原生会话禁止重叠执行。旧 `run` 交互接口仍随连接关闭取消；网页仅对上报 `backgroundRuns` 的客户端启用后台执行。账号停用和设备撤销关闭远程访问。服务器不持久保存任务正文、输出或录音。两段 TLS 在可信服务器终止，服务器会转发并可见内容。Nginx 需保留 Upgrade 头、关闭缓冲、允许长读超时。

网页每 4 秒通过同一 WebSocket 中转并行请求 `sessions.list` 与当前会话的增量 `sessions.get`；不订阅任务的逐字输出。切换会话立即读取完整分页历史，回到可见标签页立即轮询；隐藏网页暂停轮询，客户端任务照常执行。每次读取核对客户端连接、项目和页面版本，旧页面的慢响应不能覆盖新会话，也不能阻塞新页面的轮询。输入、取消与提交状态只属于当前会话，其他会话的任务不限制导航或创建新会话。

## 共享协议

工作台新增 `projectSettings`、`sessionManagement` 和 `taskQueue` 能力标记。`services.update` 只更新原项目名称和已授权目录，保存原配置备份，不改项目 ID、历史工作目录、原生会话或录音；新任务使用当前项目目录。目录修改须等待该项目任务、排队消息及录音结束。`sessions.rename/archive/delete` 核对项目归属，归档列表使用 `sessions.list` 的 `archived:true` 分页；删除写入 `deletedAt`，保留本机历史、原生上下文和附件作为恢复数据。

网页默认按会话 FIFO 排队，`tasks.run` 可显式传 `interrupt:true`，`tasks.promote` 将待执行消息提到队首并取消当前轮；等待原进程结束后再恢复原生上下文执行，IM 来信统一使用插队。`tasks.edit` 原子移出待执行队列并返回正文、附件，浏览器保存到原会话草稿后以 `body.acknowledged:true` 确认；确认丢失可重复取回。`history.db/task_queue` 保存待执行消息和去重记录，`sessions.get.session.queuedMessages` 返回排队、暂停或待取回编辑的内容。重启不自动重放任务：未执行消息保留为 paused，可检查后插队继续或编辑。客户端管理工具的 `send_to_session` 仍要求目标子会话空闲。

`internal/protocol` 定义 `Signal`、`Request`、`Event`。网页使用的主要请求：

| 请求 | 行为 |
| --- | --- |
| `services.list/add/remove` | 本机项目、执行器、允许根目录和完整授权；add 额外返回首个 Web session，重试幂等复用；移除有渠道的项目被拒绝 |
| `directories.search/create` | 在白名单内搜索、浏览目录，或在已有父目录中新建单层文件夹；规范化路径并限制符号链接 |
| `sessions.list/create/get` | 本机历史分页、搜索和原生上下文恢复 |
| `run/cancel` | 兼容交互执行，固定进程参数、2 小时执行上限 |
| `tasks.run/cancel` | 现有 Web 会话的后台执行/指定任务取消；2 小时执行上限，断开网页后继续，按请求 ID 去重 |
| `tasks.start/cancel` | SaySo 等显式派发独立 Web 会话及 daemon 后台任务，不自动发 IM 完成通知 |
| `sessions.spawn/control` | MCP 按需派生；直接父会话列出、读取、等待、继续或取消子任务 |
| `channels.get/configure/notify` | 脱敏配置读取、验证/绑定/解绑、持久通知 |
| `sayso.open/call` | 项目固定 SaySo 讨论及受限讨论/Action/录音 API |

`directoryCreate` 能力标记控制新增项目弹窗的“新建文件夹”入口。`directories.create` 使用 `path` 指定已存在的授权父目录、`title` 指定单层名称，返回 `name/path/created`，创建成功自动选入项目目录。客户端使用 `os.Root` 锚定授权范围，拒绝路径穿越、非法名称及同名文件/链接；同名真实文件夹原样复用，便于响应丢失后重试，不覆盖原有内容。旧客户端不显示创建入口。

设备凭证可访问 `/api/agent/catalog` 和 `/api/agent/tools`；后者只允许 `tasks.start`、`sessions.spawn`、`sessions.control` 与 `channels.notify`，源/目标设备必须属于同一有效账号。服务端覆盖父客户端和调用客户端身份，目标客户端允许认证源客户端只读列出和查询本机全部会话，跨客户端读取及发送/取消仍核对直接父子关系；单次等待不超过 20 秒，长结果分页。用户文本不追加分工指令，身份及能力只在 MCP 初始化说明中提供。任务只保存结果和状态，父会话自主读取及交付，不自动发 IM 完成通知；旧队列原样归档，详见会话模型。服务端通过现有目标 WebSocket 建立短暂工具连接，等待 ready 后发送请求，最多 25 秒。设备离线明确失败，不向任意 URL/命令代理。详见 [会话模型](session-model.md)。

## 本地数据与权限

Windows MSI 1.1 使用固定 `cmd/agent-host`，业务 core 在 MSI seed 或受保护的 `runtime/versions/<sha256>`。RemoteAgent 维持 LocalService + 原 SID；RemoteAgentUpdater SYSTEM 服务信任绑定的 HTTPS 站点，校验清单、摘要和发布序号，写状态并控制原服务，不执行下载的业务代码。普通用户经本机命名管道更新，日常无 UAC。匿名 worker 管道先 prepare 验证存储，再 activate 执行业务。停止状态、任务、录音及上一稳定版受事务保护。公开 `/updates/v1/windows/{arch}.json` 和 core 下载不使用业务凭据。宿主 3 不要求发布签名，兼容旧运行记录；旧宿主需一次管理员替换。当前协议见 [客户端维护](client-maintenance.md)，旧更新框架设计保留供追溯。

客户端配置保存设备身份、服务器、项目、允许目录、写入策略及渠道 Secret。`history.db` 保存 Web/IM 会话、原生 ID、聊天记录、任务来源和通知队列。SaySo `sayso/state.json` 原子保存讨论/Action，录音在 `sayso/recordings/`。升级保留全部目录；旧空 Kind 视作 Web，旧 SaySo 按相同工作目录绑定到原项目并保留原讨论/录音 ID，其他执行器项目独立创建绑定。

浏览器按稳定账号/客户端/项目/会话 ID 保存草稿、已完成上传的附件引用与有界消息缓存；不缓存设备凭据、模型 Token 或渠道 Secret。缓存优先展示，远端完整页替换旧历史，草稿与待确认发送记录单独校对；存储不可用时回退内存。退出账号不会向其他账号加载原缓存。离线可读已有缓存并编辑草稿，执行与上传必须重新连接客户端。

`attachments.write/read` 经原有认证 WebSocket 分片传输，单块 32 KiB，完整文件存 `attachments/<sessionId>/`；随机 ID、os.Root 路径约束、重复分片校验和完整状态限制跨会话访问/越界。客户端解析已完成引用后生成本地路径，历史只记录名称/MIME/大小/ID；图片传给 Codex --image（含 resume），其他文件加入 stdin 的附件说明，不执行上传内容。网页使用 blob 预览白名单图片，其他类型仅下载。

项目移除先阻止该项目新任务并备份原配置；有渠道时需明确确认解绑。移除只改登记，不删除历史、录音或工作目录。客户端 OS 在创建时固定，兑换不匹配系统不消耗邀请；恢复凭证也不能更换系统。运行元数据上报 clientVersion/permissionMode/attachments 能力，网页以真实能力显示权限，并把 Session ID 放入标题说明；操作日志仅记录会话 ID、版本和脱敏错误，不记录正文或凭据。

所有模型调用按会话隔离；同设备、同项目的不同 Web/IM 会话和 SaySo 分析可并发运行，同一原生会话仍顺序执行以保留上下文。取消只作用于指定任务，维护更新跟踪并等待全部任务；强制更新取消全部任务。按当前产品要求，Web、IM、SaySo 均完整授权：Codex `danger-full-access` / `approval_policy=never`，Qoder `bypass_permissions`，Antigravity (`agy`) `--no-server --input-format stream-json --output-format stream-json --dangerously-skip-permissions --disable-slash-commands`（通过 stdin NDJSON 传入提示词、`--conversation` 续办、临时 `--add-dir` + `--settings` 注入单次 `remote_agent` MCP，并在开启本机 `web-proxy` 且未覆盖代理环境变量时向 `agy` 子进程注入 `HTTP_PROXY`/`HTTPS_PROXY` 及 `NO_PROXY`）。旧 allowWrite=false 配置读取时内存迁移为 full，项目注册仍检查允许目录；旧 Windows 文件系统 RX 授权须通过 connect 的管理员服务配置更新。MCP 注入仅当前进程生效，Windows npm `.cmd` 路径使用经过原生 PowerShell/shim 验证的参数编码。

SaySo 仅接受预定义的 state/settings/projects/sessions/actions/runs/audio 路径，禁止任意 URL/文件路径。录音仅用户主动在网页开始；按 16 KB 分片，经 139 转发至客户端，每段限 64 MiB。未完成上传在断连/重启后清理，页面提供备份；浏览器崩溃前尚未停止的录音不能保证恢复。Action 派发创建新 Web 会话，保留动作/讨论关联及取消入口。

## 身份、模型代理与部署

本机 Web 代理与模型代理独立，默认关闭；`web-proxy on/off/status` 保存开关，daemon 每秒读取并应用，只绑定回环地址。Windows on 先核对本机健康端点的客户端 ID、验证 GitHub CONNECT，再私有备份并设置当前用户 WinINET 系统代理；off 先恢复原代理/PAC/自动检测，再关闭监听，外部修改予以保留。HTTP 及 CONNECT 按域名路由：GitHub/附件、ChatGPT、OpenAI、Google 及 Antigravity (`agy`) 相关主域、子域与官方更新主机经鉴权 `/api/agent/web-proxy` WebSocket 到 139，其他请求由客户端直连。139 仅接受规则内 80/443，原 DNS 失败或返回 Fake-IP 时经固定公网解析器 IP 的 HTTPS 查询真实公网 IPv4，仍拒绝非公网地址并固定目标 IP；CONNECT 保持目标 TLS，中转失败不直连回退。旧开关原样保留，新设置优先。Codex 安装/更新/setup 安装不含凭证的 skill。详见 [Web 代理说明](web-proxy.md)。

仅管理员创建平台账号，bcrypt 密码，30 天 HttpOnly 登录 Cookie，同源写请求。用户名 Unicode 归一比较并保持稳定账号 ID；改名/改密码撤销已有会话。账号停用阻止设备、绑定、模型与工具访问，不能移除最后一名有效管理员。

个人模型 Token 使用 SHA-256 验证；新 Token 另以 AES-GCM 加密保存，只有所属账号可通过同源 POST 再次读取/复制。普通及管理员列表仅返回元数据，管理员不能读取他人的 Token。旧哈希记录继续有效但无法复制，不提供补存入口。绑定时凭设备认证幂等申请设备关联 Token，默认 codex setup 使用该绑定并显示账号名/ID；手动粘贴的 Token 经 `/api/token/account` 验证账号。数据库旁的 `<数据库路径>.token-key` 必须与数据库成套备份恢复；密钥丢失且已有密文时拒绝生成替代密钥。

设备修复复用本地绑定；owner-only `/api/agents/{id}/rebind` 另外生成 15 分钟恢复凭证，生成时不影响旧设备。兑换核对 expectedId 后事务替换同设备 credential，保留项目和 Token；客户端在兑换前私有保存候选凭证与原配置备份，HTTP 响应丢失或写配置失败可用 `.rebind-pending.json` 继续。设备凭证成功更新才关闭旧连接。原配置和全部备份均丢失时，服务端无法恢复只存本机的 IM Secret。

`/codex/v1` 适配固定 loopback 网关，使用服务器私有服务凭证，允许 Responses/Compact/模型目录及 SSE，替换授权并剥离路由覆盖。全实例最多 20 个活动模型请求，与 loopback 连接池及 139 后端容量一致；32 MiB 请求体、30 分钟期限，等待上游响应头最多 3 分钟，以容纳后端凭证刷新及首次响应，SSE 及时 flush。账号停用取消活动请求；不存储模型正文。

139 网关账号管理使用独立控制 Token，与模型服务 Token 分开。管理员通过白名单 API 获得账号状态、重新授权 URL/设备码、取消和切换活跃账号；各账号独立 CODEX_HOME，旧 OAuth 原地保留。添加账号不自动切换当前代理账号。

网关 URL 仅允许字面 loopback IP 的 HTTP 根地址，关闭重定向和环境代理。私有凭证源文件为 0600；systemd `LoadCredential` 下发到规范的 `/run/credentials/<unit>`。只有受保护 credential 命名空间内允许 0440，普通组可读文件仍拒绝。

生产升级停止服务后备份 bbolt 数据库、二进制/dist、env、Nginx 和 systemd unit，成套回滚，不用旧进程打开已经迁移的新数据库。保留 `/openai/` 旧入口、旧模型 Token、注册设备和原 OAuth。服务器、六平台客户端及 x64/ARM64 MSI 必须使用同一提交构建；发布前运行 Go tests/vet、Linux race、JS 检查、SaySo 可复现构建及隔离 Windows MSI/SCM 验收。

## 代码目录

| 目录 | 职责 |
| --- | --- |
| `cmd/server`、`internal/server`、`internal/store` | 账号/设备、139 中转、项目目录与机器人唯一绑定、模型入口 |
| `cmd/agent`、`internal/agent` | daemon、服务/MSI 环境、CLI/MCP、项目/历史、后台任务、IM 与 SaySo |
| `cmd/personal-gateway`、`internal/personalgateway` | 139 原生 Codex 网关与多账号设备授权 |
| `internal/codexsetup` | 官方 Codex 安装校验与配置备份/合并 |
| `web`、`sayso-ui` | 内嵌工作台与 SaySo React 源码/产物 |
| `tools`、`packaging`、`deploy`、`.github/workflows` | 六平台构建、MSI、系统服务、部署与验证 |

## 账号待办与 Android

账号待办采用默认主机单一存储：服务器 `meta/todo-host:<userId>` 只保存客户端及代次指向，清单与回复回执位于该主机 `history.db/account_todos/<userId>/<generation>`。网页与客户端 API 均由服务器按已认证账号路由，客户端凭据不能选择其他账号。存储、迁移和回复投递使用服务器在 `open` 上标记的 `accountTools` 连接；网页无法自行构造该标记。待办变更及迁移按账号互斥；新主机代次复制完毕后 CAS 切换指向，旧代次保留。

回复先持久保存 pending 回执，再以待办 ID 和回复 ID 派生的稳定任务 ID 调用来源客户端 `todos.deliver`，进入原项目/会话的持久任务队列；目标接收后确认 delivered，丢失确认可去重重试。普通网页不能直接向 IM 会话提交 `tasks.run`，待办投递由受限账号工具连接授予内部 IM 继续能力。新 API、MCP 工具及故障恢复见 [todos-android.md](todos-android.md)。

`android/` 通过 WebView 复用工作台，原生层仅管理站点、文件/音频授权和更新，不存客户端执行凭据。发布工作流使用持久签名，版本化 Release 和固定 `android-latest` 更新入口；更新经 gh-proxy 下载并验证 APK 哈希、应用身份、版本与已安装签名。发布凭据和真实手机覆盖更新需单独验收。
# 分层 Agent（2026-11-03）

CEO、客户端管家、项目管家以稳定 scope 系统 Service 表示，沿用 client/project/session 身份。CEO 和客户端管家使用配置目录下独立 workspace，项目管家以 ManagedProject 关联原项目和目录；原历史与录音保留。CEO 位于默认主机；已建立 CEO 后默认主机切换会拦截，完整迁移尚未提供。

网页 `GET /api/assistants`、`POST /api/coordination`；设备对应 `/api/agent/assistants`、`/api/agent/coordination`。操作包含 resolve、dispatch、read、reply、cancel；服务器经 accountTools 标记的 `coordination.call` 中转至客户端，网页不能伪造该标记。139 只保存路由元数据和请求摘要，正文及结果存客户端。

history.db 中 `coordination_work/outgoing/pending/inbox/replies` 分别保存工作、已接受委派、每轮回报 outbox、接收去重和续办回执。任务完成从 task_queue 和最终文本恢复；结果 ACK 后才确认交付；内部汇总轮次不作为用户消息显示。委派轮次等待下游回报后再逐层汇总。replyHandle 经账号、来源与原会话校验，网页可直接回复结果或经验证的后代结果；设备工具仅能管理本会话派工。引用有效期 30 天，路径最多 6 层并阻止循环。

CEO SaySo 的 Action 先保存带稳定 run/request ID 的派工队列，再在锁外经 139 派给客户端/项目管家；断线和重启保留远程运行状态。结果回到独立 CEO Web 回报会话，SaySo 通过持久查询恢复 Action 结果。原项目讨论保留。详见 [分层协作报告](reports/2026-11-03-agent-hierarchy-release.html)。
