# Pica 对 Magpie 的删减记录

Pica 独立维护，`origin` 指向 [roiding/Pica](https://github.com/roiding/Pica)。
上游是 [yetone/magpie](https://github.com/yetone/magpie) 的 `main`，不经个人 fork，不合并上游历史。

本文件只记录从 Magpie 移除或迁出 Pica 核心的功能。保留和改造后的行为以源码及 `docs/subsystems/` 中的对应说明为准。

## 已删减功能

- **Agent 客户端管理：**移除客户端自动安装和更新；只自动检测六个内置客户端及已启用插件提供的客户端；配置被外部修改时不再自动覆盖，只提醒。
- **Provider 供应商管理：**移除内置官方订阅适配、自动扫描客户端账号、内置订阅后台续期与自动迁移，以及供应商专属签到；移除出站代理组及其自动测速和故障切换。
- **峰时倍率：**移除对插件供应商按供应商、端点或模型名推断峰时规则；插件按模型显式提供数据，Magpie 非插件内置规则保留。
- **Routing 路由管理：**移除对单轮最终回答的 AI 二次审核。
- **Gateway 网关：**移除内置 `generate_image`、`generate_video`、`generation_result`、`analyze_image` 工具及其 MCP/CLI 入口；移除网关代搜、搜索源配置与回退、内置搜索 MCP。
- **Middleware 中间件：**移除针对特定供应商或中转站的硬编码错误修复，由插件按需处理。
- **Usage 用量统计：**移除从客户端历史会话补算网关外用量、Usage › Context 的客户端会话上下文分析与自动调优、S3/Azure Blob 云端请求归档、OpenTelemetry 上报和 Magpie 官方遥测；Agent 不再直接调用请求调试管理 API，改用 Settings MCP。网关请求详情仍保留按需查看上下文。
- **Notifications 告警推送：**移除 Bark、Telegram、Discord、Pushover、钉钉和 Server酱内置推送适配。
- **Sessions 会话管理：**移除独立的历史会话管理页面及客户端会话的读取、浏览、搜索、导出、恢复和跨客户端迁移；移除网关完整对话录制。
- **Library 资源库：**移除 Magpie Browser 浏览器扩展及其内置 MCP；移除 Magpie Mailbox 跨客户端消息功能及其 MCP/CLI 入口。
- **Sharing 资源分享：**移除在线发布、社区浏览、点赞、分享链接导入和路由组版本检查。
- **Memory 共享记忆：**移除整个内置记忆模块及其 MCP、指令摘要注入、会话记忆提取、自动整理和语义检索。
- **Artifacts 生成物管理：**移除集中管理、预览、版本管理、发布和在线分享。
- **Backup & Sync 备份同步：**移除 S3、Azure Blob、Google Drive 和 GitHub 同步渠道，只保留坚果云 WebDAV。
- **Privacy 隐私：**移除将敏感请求自动转发至可信本地模型。
- **UI 界面：**移除内置网页聊天界面、网关页聊天入口、`/deepseek-chat/` 专用路由，以及商业推广和赞助商推荐。
- **Update 更新：**移除 Magpie 官方版本检查、下载和更新来源。

## 最近获取的未同步快照

最近获取时间为 2026-12-25；从上游 `main` 获取的浅克隆提交为
`67fcf56cdaa2c6ff74c60f726f277bfc3d378274`（提交时间 2026-12-25
13:23:47 +08:00）。该快照尚未审阅或同步到 Pica；下方同步记录的
`cff339b9907eee3372338f26242f569a695db7c4` 仍是已审阅基线。

## 同步记录

每次审阅完一批上游改动后，在下方末尾追加日期、上游完整提交哈希、采纳及跳过的内容。最后一行是已审阅到的位置，不代表 Pica 包含此前的所有改动。暂缓的改动记下原比较区间和路径，方便补取。

```text
2026-12-15 cff339b9907eee3372338f26242f569a695db7c4 首次完整导入，保留 LICENSE 和 THIRD_PARTY_NOTICES。
```

首次导入的 14,423 个文件对应 Git 树 `92f33744c650c5776469db11a15c7d10344082bf`（不含本文件）。

## 选择性同步

在 Pica 根目录、工作区干净时执行。临时仓库只取两个端点，查看具体差异时才下载文件内容。

```sh
base=$(awk '/^[0-9]{4}-[0-9]{2}-[0-9]{2} / {sha=$2} END {print sha}' UPSTREAM.md)
tmp=$(mktemp -d)
git init -q --bare "$tmp"
git -C "$tmp" remote add magpie https://github.com/yetone/magpie.git
git -C "$tmp" fetch --depth=1 --no-tags --filter=blob:none magpie \
  "${base}:refs/pica/base" refs/heads/main:refs/pica/tip
git -C "$tmp" rev-parse refs/pica/tip
git -C "$tmp" diff --no-renames --name-status refs/pica/base refs/pica/tip
```

若有更新，先看清单，再把下例的 `internal/gateway/` 换成要采用的具体文件或目录。检查跨目录依赖，避免恢复 Pica 已删的功能。

```sh
git -C "$tmp" diff --binary refs/pica/base refs/pica/tip -- internal/gateway/ > "$tmp/selected.patch"
git apply --check "$tmp/selected.patch"
less "$tmp/selected.patch"
```

检查通过且确认需要时，执行 `git apply "$tmp/selected.patch"`。有冲突则手工移植，不整目录覆盖。
核对 `git diff` 和新增文件，验证受影响的功能；全部审阅完再用上面输出的 `tip` 哈希追加记录。
最后删除本次创建的临时目录。不要直接对 Magpie 执行 `git pull`。
