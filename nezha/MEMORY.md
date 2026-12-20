# OH2P + 哪吒长期记忆与数据保留规则

本文是长期记忆、会话记录、每日笔记、日志和备份的**必须落实规则**，属于正式 24/7 部署验收项，不得在后续开发中省略。

## 存储位置

- 长期记忆：`/overlay/oh2p/pico/home/workspace/memory/MEMORY.md`
- 每日笔记：`/overlay/oh2p/pico/home/workspace/memory/YYYYMM/YYYYMMDD.md`
- 会话原始记录：`/overlay/oh2p/pico/home/workspace/sessions/*.jsonl`
- 记忆归档：`/overlay/oh2p/pico/home/workspace/memory/archive/`
- 本地备份：`/overlay/oh2p/backup/memory/`（有 TF 卡后同步到 TF 卡）
- 运行日志：`/overlay/oh2p/chat.log`、`/overlay/oh2p/pico/pico.log`、`/data/open-xiaoai/logs/client.log`

## 必须执行的六条规则

### 1. `MEMORY.md` 大小上限与归档

- `MEMORY.md` 最大控制在 **4KB–8KB**。
- 超过上限时，先备份当前文件，再把较旧或低频内容移入 `memory/archive/`，然后生成精简版 `MEMORY.md`。
- 精简版必须保留：用户明确要求长期记住的事实、稳定偏好、称谓、时区、语言、正在进行的长期任务；不得丢失用户明确要求“必须记住”的条目。
- 归档文件命名包含日期，例如 `archive/MEMORY-20261220.md`。
- 写入必须使用原子替换或“先备份、再覆盖”，避免掉电造成空文件。
- 写入 `MEMORY.md` 时严禁保存 API Key、密码、令牌、设备配对私钥等凭据。

### 2. 定期去重、合并同类记忆

- 定期检查 `MEMORY.md`，合并重复或同类条目。
- 发现新旧偏好冲突时，以用户最新明确表述为准，并删除或标注被替代的旧条目。
- 保留每条关键记忆的来源日期或简短依据，便于判断是否过期。
- 整理时不得编造用户未提供的信息。

### 3. 每日笔记保留 30–90 天，过期归档

- 每日笔记 `memory/YYYYMM/YYYYMMDD.md` 只保留最近 **30–90 天**为活跃记录。
- 超过保留期的每日笔记移入 `memory/archive/`，可按月份归档或压缩。
- 进入模型提示词的仅限 `MEMORY.md` 和最近几天每日笔记；旧笔记不自动注入。
- 主动删除或归档前必须先做备份。

### 4. 会话原始文件按时间或数量清理

- `sessions/*.jsonl` 和对应 `.meta.json` 必须按时间或数量设置保留策略，例如保留最近 30 天或最多 200 个会话，二者任一超限即清理。
- 清理前备份或归档；不得删除当前正在使用的会话。
- 会话上下文可依赖 PicoClaw 的自动摘要/压缩（当前 `summarize_message_threshold: 20`、`summarize_token_percent: 75`），但磁盘原始文件仍需单独清理，不能把上下文压缩当作磁盘清理。
- 清理后需要确认 PicoClaw 网关仍能正常读写当前会话。

### 5. 日志轮转

- 客户端、服务端、PicoClaw 网关日志必须轮转，不能无限追加。
- 建议单个日志文件上限约 256KB–1MB，保留最近 1–3 份历史日志；已有启动脚本会在大文件时重命名为 `.1`，正式部署需验证并补充定期轮转。
- 日志不得记录 API Key、密码、令牌、配对私钥和完整敏感语音内容。

### 6. 记忆文件本地备份，避免误删

- 每次修改 `MEMORY.md`、归档每日笔记或清理会话前，先备份相关文件到 `/overlay/oh2p/backup/memory/`。
- 建议每日自动备份一次，保留最近 7 份；重要修改前额外做一次时间戳备份。
- 有 TF 卡后，把备份同步到 TF 卡；无 TF 卡时备份仍在 `/overlay` 上，并记录其掉电风险。
- 必须提供恢复步骤：从备份文件恢复 `MEMORY.md` 和每日笔记，恢复后核对文件大小、内容和权限。
- 禁止把包含用户记忆或密钥的备份提交到 Git 仓库。

## 实施状态与验收

当前状态（2026-12-20，哪吒实机）：

- [x] 已在 `AGENT.md` 写入记忆使用与禁用凭据要求；
- [x] 已初始化 `memory/MEMORY.md` 基础模板（当前 561 字节，权限 600）；
- [x] `memory-maintain.sh` 实现 `MEMORY.md` 超过 8KB 时先备份、归档并保留最近约 4KB 精简版；
- [x] `memory-maintain.sh` 实现每日笔记超过 60 天归档到 `memory/archive/daily/`；
- [x] `memory-maintain.sh` 实现非当前会话按 30 天归档、最多保留 200 个会话，`nezha-main` 当前会话不清理；
- [x] `memory-maintain.sh` 实现 `chat.log`、`pico.log` 超过 1MiB 截断轮转；音箱 `init.sh` 对 `client.log` 超过 256KB 定期轮转；
- [x] 每日备份到 `/overlay/oh2p/backup/memory/daily/`，保留最近 7 天，并实测 `restore-memory.sh` 恢复成功；
- [x] `nezha-maint` procd 服务每小时运行维护脚本；测试夹具下得到 `MAINT_OK`，当前会话与日志轮转均验证通过；
- [x] 相关脚本已归档到仓库 `nezha/ops/`；
- [x] 每小时维护中自动删除 `MEMORY.md` 的完全重复内容行（保留标题和顺序，修改前备份），夹具验证 `MEMORY_DEDUPED`；
- [ ] 语义级定期去重、合并同类记忆与冲突裁决（需调用模型或人工确认，尚待实现）；
- [ ] TF 卡同步与掉电恢复验证（TF 卡未到位）。

上述未完成项在正式部署前必须实现并记录测试结果；不得仅依赖 `AGENT.md` 的提示词约束。

### 2026-12-20 维护夹具验证结果

使用 `/tmp/maint-test` 隔离环境验证，不触碰生产记忆：

- 101605 字节测试 `MEMORY.md` → 精简为 4206 字节，最近内容保留，完整副本归档到 `archive/MEMORY-*.md`；
- 2024 年旧每日笔记 → 归档到 `archive/daily/202401/`；
- 旧会话及测试会话 → 归档到 `backup/memory/sessions-archive/`，`nezha-main` 当前会话保留；
- 1100000 字节 `chat.log`、`pico.log` → 轮转为 `.1`，活动日志截断为 0 字节；
- 从每日备份恢复后 `MEMORY.md` 恢复为 101605 字节，内容 900 行全部核对存在；
- 生产环境首次维护产生 `20261220-182355 MAINT_OK`，每日备份已生成；
- 备份保留夹具（9 个旧日期 + 当日）最终仅保留当日和最近 6 个旧日期，共 7 份，按日期字典序倒序清理，修复了按 mtime 排序在同秒创建夹具下误删当日备份的问题。
