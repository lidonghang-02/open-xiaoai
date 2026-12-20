# OH2P + 哪吒当前部署与运维说明

更新日期：2026-12-20。本文记录当前实际部署状态；密钥、令牌、配对私钥不写入仓库。

## 架构

```text
小米 OH2P 1.62.41（boot1 + system1 定制根文件系统）
  ├── 原生 ASR → /tmp/mico_aivs_lab/instruction.log
  ├── oh2p-client（ARMv7，/data/open-xiaoai/oh2p-client）
  │     └── TLS 1.3 双向认证 WSS → 哪吒 192.168.1.6:4399
  └── 原厂 TTS / 打断
哪吒 D1-H（Tina Linux，/overlay 持久化 NAND UDISK）
  ├── procd: nezha-pico  → PicoClaw gateway 127.0.0.1:24401
  ├── procd: nezha-chat  → chat-d1 192.168.1.6:4399（-pico-config）
  ├── procd: nezha-maint → 每小时记忆/日志维护
  └── PicoClaw → DeepSeek V4 Pro（deepseek-v4-pro，API 基于官方接口）
```

## 文件与目录

- 哪吒根工作目录：`/overlay/oh2p`，权限 700
  - `chat-d1`、`pair/`（CA、服务端证书与私钥、监听证书）
  - `run-chat.sh`、`run-pico.sh`、`chat.log`
- PicoClaw：`/overlay/oh2p/pico`
  - `pico-d1`、`bridge.json`（600，仅本机网关 URL/token）
  - `ca.pem`（HTTPS 根证书包）
  - `home/config.json`（600，DeepSeek API key 仅存于此）
  - `home/workspace/`：`AGENT.md`、`SOUL.md`、`USER.md`、`memory/`、`sessions/`、`cron/jobs.json`
- 备份：`/overlay/oh2p/backup/memory/`，权限 700
- 服务脚本：`/etc/init.d/nezha-{pico,chat,maint}`，启动链接 `/etc/rc.d/S9[6-8]nezha-*`
- 音箱：`/data/open-xiaoai/{oh2p-client,pair/,logs/}`，开机启动 `/data/init.sh`（rc.local 调用）
- 仓库运维模板：本目录 `ops/`

## 启动、停止与检查

```sh
/etc/init.d/nezha-pico restart
/etc/init.d/nezha-chat restart
/etc/init.d/nezha-maint restart
netstat -tln | grep -E '4399|24401'
ps | grep -E 'pico-d1|chat-d1|maint-loop'
tail -n 20 /overlay/oh2p/chat.log
tail -n 20 /overlay/oh2p/maint.log
```

音箱端：

```sh
ps | grep -E 'oh2p-client|mico_aivs_lab'
tail -n 20 /data/open-xiaoai/logs/client.log
```

## 已实测的状态（2026-12-20）

- 音箱：`boot1/system1` 为 1.62.41 补丁系统，内核 `4.9.61`（2026-11-03）；Wi-Fi 正常，IP `192.168.1.18`；USB ADB 可进入；SSH 22 端口监听。
- 原生链路：`instruction.log` 包含 `SpeechRecognizer/RecognizeResult` 与 `SpeechSynthesizer` 事件；固定测试和真实 DeepSeek 回答均产生 `TTS_OK`。
- 触发规则：客户端转发所有非空最终 ASR 文本，服务端沿用上游规则（`custom_replies` 精确匹配 → `请/你` 前缀 → 打断词）。原生指令不命中时留给小米。
- 防双答：`stop_tts` 带 `abort_native=1`，音箱客户端重启 `mico_aivs_lab` 并等待 3 秒后再执行 TTS；连续实测未再出现两个完整回答。
- 模型身份：工作区已明确中文语音助手 + DeepSeek V4 Pro，网关实测回答“我是一个中文语音助手，底层使用的是 DeepSeek V4 Pro 模型。”
- 自启动：哪吒 `adb reboot` 后 `nezha-pico`、`nezha-chat` 自动启动并监听端口；音箱 `adb reboot` 后 `/data/init.sh` 自动启动客户端并重连。
- 自动恢复：`killall pico-d1` 和 `killall chat-d1` 后由 procd 分别拉起，端口恢复监听。
- 主动通知：`chat-d1` 保持一个长期 PicoClaw WebSocket 连接；测试中其他连接向 `nezha-main` 会话发送消息时，服务端作为主动消息调用 `speak_text` 并产生 `TTS_OK`（测试时静音，已恢复音量 60）。
- 记忆维护：`memory-maintain.sh` 在隔离夹具中验证 8KB 归档精简、旧每日笔记归档、旧/超量会话清理且保留 `nezha-main`、1MiB 日志轮转、备份恢复；生产首次运行 `MAINT_OK` 并生成每日备份。
- 音量：测试前后均核对 `mphelper volume_get` = 60。

## 尚未完成的验收

- 20 条普通指令零接管、20 条问答仅答一次、10 次打断的完整人工听测；
- 真实语音创建三分钟后提醒并实际听到主动播报；
- 语义级记忆去重合并；
- TF 卡迁移、独立供电、10 次真实断电、断网一夜、168 小时连续运行；
- 原厂系统恢复演练与 TF 卡备份同步。

## 恢复原厂系统注意

- 当前可用槽位为 `boot1/system1`。之前误刷的 `system0` 与旧 `boot0` 内核不匹配，不能把 `system0` 当作可用回退。
- 原厂 1.62.41 OTA 包与 `boot.img.encrypt` 保存在电脑工作目录（不入库）；恢复时需通过 Windows 官方 `update.exe` 进入 USB 维护模式，将原厂 `root.squashfs` 写回 `system1` 并确认 `boot_part=boot1`。
- 恢复操作前先备份 `/overlay/oh2p/pair`、`/overlay/oh2p/pico/home/workspace` 和 `/data/open-xiaoai`，并确认已获得完整原厂固件校验值。
