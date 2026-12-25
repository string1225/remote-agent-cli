# Web 代理与 Codex 客户端技能

## 开关与使用

Web 代理默认关闭。升级或读取旧配置不会自动启用；原来明确开启过 GitHub 代理的配置会继续沿用。绑定后的客户端提供以下命令；自定义配置加 `--config PATH`：

```text
remote-agent web-proxy status
remote-agent web-proxy on
remote-agent web-proxy off
```

`on` 优先沿用已配置的监听地址，首次默认 `127.0.0.1:17891`；可用 `--listen 127.0.0.1:PORT` 指定优先尝试的端口。端口被其他程序占用或不可绑定时，命令自动在相同回环 IP 上选择空闲端口，打印原地址、新地址并保存配置，不停止其他程序。已有监听只有通过本客户端身份检查才会复用；新端口在服务绑定前被抢占时最多重试三次。随后等待本机健康检查核对客户端身份，并检查经 139 的 GitHub CONNECT。检查通过后，Windows 自动启用当前用户的系统代理；失败时返回明确错误，系统代理保持原设置。常驻客户端未运行或版本过旧时须先升级并启动服务。

Windows 系统代理（包含 PAC、自动检测、服务器及例外）先备份至 `~/.remote-agent/web-proxy-system.json`，仅当前用户与 SYSTEM 可读。`off` 先恢复原系统设置，再清除代理开关，避免浏览器仍指向已关闭端口；其他程序/用户后来修改的代理设置予以保留。恢复快照另存 `.restored`。重复 `on` 不覆盖原始恢复点。此联动不需要管理员权限，不新建服务或计划任务。

`on/off` 同时管理当前用户全局 Git 的 `http.proxy`，跟随实际监听端口，因此普通 `git clone/fetch/push` 无需再传 `-c http.proxy`。仅在本机监听和 139 CONNECT 检查通过后配置；原有代理值私有备份至 `~/.remote-agent/web-proxy-git.json`，重复开启/换端口保留最初恢复点，关闭先恢复再停监听。其他 Git 配置不改，外部后来修改的代理保留。全局包含文件或 URL 专用设置覆盖 GitHub 的有效代理时会报错并恢复原值，不宣称同步成功；仓库级和环境覆盖仍按 Git 优先级生效。SSH 协议不使用此 HTTP 代理。未安装 Git 时仍可开启网页代理。

常驻客户端每秒读取开关；监听失败会重试，切换时停止原监听与活动隧道，不重启远程任务服务。`status` 分别返回配置启用、经身份核对的监听就绪、Windows 系统代理启用及是否指向本客户端。macOS/Linux 仍需在应用中选择代理。端口占用和中转失败写入脱敏日志，不记录凭证。

开关单独存于配置旁的 `config.json.web-proxy.json`，不改设备配置，避免项目设置的旧快照覆盖代理开关。更新前保留精确备份 `config.json.web-proxy.json.backup-<时间>`，保留未知代理设置。写入失败保留原文件和备份；恢复前停止客户端及其他配置操作，再用备份覆盖代理设置后重启。该文件不含凭证，原设备、渠道、项目、会话和录音均保留。

没有新设置文件时读取旧 `config.json.github-proxy.json`。首次修改从旧文件复制设置并备份，旧文件保留不动；新文件始终优先，因此 `off` 不会被旧 `on` 重新启用。旧客户端的 `/api/agent/github-proxy` 入口仍由服务器保留供升级过渡。

前台临时运行使用 `remote-agent web-proxy run [--listen 127.0.0.1:PORT]`，Ctrl+C 停止。此模式不改变保存的开关或系统代理。`on` 在常驻客户端未就绪时只保留开关并报错，不接管系统网络；按原安装方式启动客户端后重试。

开启后供单次 Git/curl 请求使用；以下示例假设实际端口仍为 `17891`。自动切换后，以命令输出或 `remote-agent web-proxy status` 的 `listen` 为准，更新显式指定代理的应用：

```text
git -c http.proxy=http://127.0.0.1:17891 ls-remote https://github.com/OWNER/REPO.git
git -c http.proxy=http://127.0.0.1:17891 clone https://github.com/OWNER/REPO.git
curl --proxy http://127.0.0.1:17891 https://api.github.com/
curl --proxy http://127.0.0.1:17891 https://chatgpt.com/
curl --proxy http://127.0.0.1:17891 https://example.com/
```

Windows 的 `on/off` 管理当前用户系统代理；三平台均同步当前用户 Git HTTP 代理，不改持久环境变量。其他平台可在应用中手工选择代理。支持普通 HTTP 请求转发和 HTTPS CONNECT，逐次按请求目标路由；重定向后的新请求重新选择路线。

| 目标 | 路线 |
| --- | --- |
| `github.com`、`githubusercontent.com`、`githubassets.com` 及其子域 | 经 139，覆盖 API、raw、codeload、发布附件和 LFS |
| `chatgpt.com` 及 `*.chatgpt.com` | 经 139，包含 CONNECT 内的 HTTPS/WSS |
| `openai.com`、`google.com` 及其子域 | 经 139，包含 API 和网页路径 |
| `antigravity.google`、`googleapis.com`、`googleusercontent.com`、`gstatic.com`、`pki.goog`、`gvt1.com`、`gvt2.com` 及其子域，以及 `auth.cloud.google`、`antigravity-cli-auto-updater-974169037036.us-central1.run.app`、`antigravity-hub-auto-updater-974169037036.us-central1.run.app`、`us-central1-apt.pkg.dev` | 经 139，覆盖 Antigravity (`agy`) 安装/更新、OAuth/SSO 登录、Cloud Code / AI Code / Gemini / Vertex API 与资源下载 |
| 其他目标 | 客户端直接连接，正常放行 HTTP/HTTPS；不要求 139 在线 |

139 中转仅接受规则内域名的 80/443；中转目标其他端口明确报错，不回退直连。其他站点的 CONNECT 允许有效目标端口。该服务是显式 HTTP 代理，不会接管未指定代理的应用流量。

## 传输与权限

中转流量：本机应用 → 回环代理 → 已绑定 139 站点的 `/api/agent/web-proxy?id=…&target=…` WebSocket → 规则内目标 TCP 80/443。支持 `/agents` 等站点子路径，设备凭证只放中转 Authorization 请求头，不转发本机 Proxy-Authorization。规则外流量从客户端直接连接，不发送设备凭证，也不走环境代理，避免递归代理。

CONNECT 中应用与目标的 TLS 保持原样，正常校验证书，139 不替换证书或解密 TLS。普通 HTTP 无目标 TLS，可信 139 可见中转内容。设备到公网站点使用 WSS。服务端先鉴权，再验证域名和 DNS 公网地址，直接连接已检查 IP，拒绝内网、链路本地及特殊地址；这些服务端限制不用于规则外的客户端直连。设备撤销、凭证轮换或账号停用在新建中转连接时立即生效，已有中转隧道最长约 20 秒内重新核对并关闭。

若 139 本机 DNS 失败或返回 `198.18.0.0/15` 等非公网地址，使用固定公网 IP 的 Cloudflare/Google DNS-over-HTTPS 查询真实 IPv4，并校验 HTTPS 证书、禁用环境代理和重定向，成功结果缓存 30 秒。回退结果仍需通过公网地址校验；绝不把伪 IP/内网地址直接加入白名单。这样兼容 139 上已有透明代理的 Fake-IP DNS，同时保留 SSRF 防护。

中转连接每设备最多 32 条，全服务器最多 256 条，额度包含尚未完成的连接建立。本地和 139 都只对中转目标计数；非目标网站由本机直接连接，不去 139，也不占用中转额度。普通 HTTP/CONNECT 连接仍保留 30 分钟期限及关闭清理，关闭代理会取消活动连接。中转二进制帧上限 32 KiB，有心跳、读写超时及双向关闭；139 的原 WebSocket Nginx 配置已覆盖该路由，无需开放额外公网端口。

## Codex 自动安装技能

Remote Agent 的 Unix 安装器和 Windows MSI 在安装时同步用户级 `remote-agent` skill；`codex install/update/setup` 也调用同一安装逻辑。全局共享位置为 `~/.agents/skills/remote-agent/SKILL.md`，未绑定设备或未安装 Codex 也可单独运行 `remote-agent skill install`。`remote-agent skill status` 返回安装路径、版本和是否与当前内嵌内容一致。当前运行版本在 Unix daemon 启动或 Windows worker 激活时再次同步；只暂存但未启动的版本在激活后生效，准备/探测阶段不修改技能。失败写日志且保留客户端在线，可显式重试安装。

旧 `~/.codex/skills/remote-agent` 及自定义 `CODEX_HOME/skills/remote-agent` 目录整体备份到对应 Codex home 的 `remote-agent-skill-backups/`，保留指令、自定义资源和旧备份，移出技能发现路径以避免同名重复。技能目录或迁移路径存在符号链接、冲突或锁时保留源数据并报错；不会替其他 agent 改写长期 MCP 或模型配置。Codex 官方用户级技能位置及自动发现行为见 [Agent Skills](https://developers.openai.com/codex/skills/)。

Windows 安装和服务配置给本技能目录授予 RemoteAgent 服务的更新权限，不扩展到其他用户技能。旧安装缺少该目录权限时，由所属用户运行一次 `remote-agent skill install` 即可补齐；后续服务激活继续自动同步，无需更换服务账号或重装 MSI。MSI 修复通过宿主调用当前生效的 runtime，保留后台已升级的较新 skill。

技能源为 [SKILL.md](../internal/codexsetup/skills/remote-agent/SKILL.md)，编译进客户端，介绍当前设备查询、项目/会话关系、MCP 工具、任务与通知语义、客户端维护及默认关闭的 Web 代理。技能只保存说明，不包含真实身份或凭证，也不把安装视作联网、绑定、渠道或 MCP 已可用的证明。

安装相同内容不重复写入；版本和来源摘要另存于技能目录内的 `.remote-agent-install.json`。更新前保留原同名技能文件 `SKILL.md.backup-<时间>`；拒绝链接、路径冲突及并发安装，失败保留原文件。其他技能和 Codex 配置不会由技能安装器改动。支持 CLI/MCP 的其他本机 agent 可复用 IM 推送和 139 临时文件上传；推送须有明确目标和用户授权，上传文件为公开临时分享，不能把安装 skill 当作发送或上传的授权。

## 验收边界

模拟上游测试覆盖 HTTPS 证书验证、双向大数据、CONNECT 缓冲字节、HTTP/HTTPS 直连、ChatGPT 中转、跨路由重定向、中转失败不回退、鉴权、目标限制、连接额度、关闭清理、开关和旧配置恢复。真实 139 需部署同版服务器和客户端后验证 Git clone/push、发布附件/LFS、ChatGPT HTTPS/WSS、直连、设备撤销和 Windows Service 开关；单元测试不能替代这些现场验收。

### 2026-10-26 现场修复与验证

原故障为：Windows `on` 仅保存开关、未联动系统代理；139 上的透明代理 DNS 返回 `198.18.x.x`，被公网校验拒绝，导致中转 CONNECT 502。修复版本 `9e06218` 已部署 139，并通过签名发布序号 `2026102602` 升级本机 Windows 业务核心，原 Service、设备 ID 和配置文件字节保持不变。

实际使用 Windows WinINET 的系统代理配置访问（未单独传 proxy 参数）：GitHub、OpenAI、ChatGPT、ChatGPT robots.txt 和百度均为 HTTP 200，Google generate_204 为 204，未携带凭证的 OpenAI models API 为预期的 401。关闭命令将 ProxyEnable 恢复为原来的 0 并停止监听；重新开启后为 1、监听 `127.0.0.1:17891`，健康检查和中转检查均通过。

六平台客户端、同版 Linux 服务端及 x64/ARM64 MSI 1.1.2 均已构建发布；Go tests/vet、Linux 全量 race、MSI UI 静态检查通过，未执行 MSI 安装测试。服务端原程序、数据库与加密密钥、环境和 Nginx/systemd 配置备份位于 `/var/backups/remote-agent/20261026-9e06218-proxy`。这些验证不替代真实浏览器登录、付费模型、LFS、大文件、原生 ARM64 或冷启动/退出登录验收。
