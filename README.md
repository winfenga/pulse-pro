# Pulse Pro（硬件透视仪）

按《PulsePro_软件需求规格说明书.docx》V1.0 实施的工程。当前覆盖 **M1（采集引擎）+ M3（Web/WS/鉴权）+ M4（面板编辑器）+ M2（归因堆叠 / 落盘时序库 / 告警 / GPU·NVMe·电池）+ M5（多机汇集 / mDNS / 只读分享 / 历史回看）+ M6（会话录制回放 / eBPF 探测 / 打包 / FX 特效层）+ M7（Windows provider：PDH/WMI/D3DKMT/LHM）** 与 **M13 快照骨架**。
接手先读 **HANDOVER.kb**（状态、坑、复跑命令、遗留）；SRS 逐条核对报告见 **docs/SRS-CHECK.md**（2026-12-24）。

## 目录

```
cmd/pulsed/            守护进程入口（单二进制）
internal/model/        统一指标模型（G.2 Sample / metricKey / 能力清单）+ 时序存储
internal/model/tdb.go  落盘时序库（NDJSON 小时片 + 5 分钟聚合压实 + 保留期）
internal/model/sessions.go  会话录制（ndjson 会话 + 列表/回放，M6）
internal/provider/     采集层抽象（E.3）：linux（/proc、/sys、hwmon、powercap、PSI、libdrm/nvidia-smi GPU、NVMe、电池）+ mock（合成）
internal/provider/replay.go  回放 provider（E.3 五实现之 replay，M6）
internal/alerts/       告警引擎（2.3）：阈值/基线规则、持续判定、分级、静音、人话解释
internal/cluster/      多机汇集（2.6 / M5）：push/pull/mDNS 三源、分钟桶降采样、节点总览快照
internal/server/       HTTP + WebSocket 服务（G.1 端点与帧）、最小 RFC6455 实现
web/                   内嵌前端：亮/暗 Token（B.1）、KPI 卡、实时曲线、归因堆叠图、告警条、进程表、能力清单、Agent 快照、面板编辑器、多机总览、历史回看
web/layouts/           默认布局 JSON（G.4 锁定字段）
tools/                 自检与存证脚本（WS 自检、截图、复验、M2/M5 冒烟）
Dockerfile / Makefile / install.sh  打包发布（M6：多阶段镜像 / make 目标 / systemd 安装）
```

## 构建与运行（WSL2 / Linux）

```bash
cd pulse-pro
go build -o pulsed ./cmd/pulsed
./pulsed                      # 自动选 provider（Linux → linux）
./pulsed -provider mock       # 合成数据（功耗/温度/GPU 全有）
./pulsed -addr 127.0.0.1:8420 -interval 1000 -token mytoken
./pulsed -alerts rules.json   # 自定义告警规则（2.3）
./pulsed -history=false       # 关掉落盘时序库（只用内存环）
# 会话录制回放（M6）：录一段 → 用 replay provider 回放
./pulsed -provider mock -token rec            # 录（默认 -record=true）
./pulsed -provider replay -token rp -session <sessions/xxx.ndjson>
# 本地壳多视图（M10 / I.9）：原生窗口承载 embed Web UI（Windows WebView2 / Linux WebKitGTK；引擎缺失 H.6 降级）
./pulsed -shell                                        # 默认监控墙模板
./pulsed -shell -shell-template bigscreen -shell-demo  # 大屏深链 + 每 8s 切模板演示
./pulsed -shell -shell-engine browser                  # 如实降级：默认浏览器（H.6）
# 打包
make check && VERSION=v0.1.0 make build       # 或 docker build -t pulsed:v0.1.0 .
# 多机（2.6 / M5）：leaf 推送快照到 hub；hub 侧也可 mDNS 自动互见
./pulsed -addr 127.0.0.1:8423 -provider mock -token hubtok -node pulse-hub
./pulsed -addr 127.0.0.1:8424 -provider linux -token leaf1 -node pulse-leaf \
  -peer http://127.0.0.1:8423 -peer-token hubtok
```

启动横幅打印带 Token 的 URL；浏览器打开 `http://localhost:8420/?token=...`。
WSL2 内运行时 Windows 浏览器可直接访问 localhost（localhostForwarding，附录 D.5）。

## SRS 对照

| SRS | 状态 |
|---|---|
| G.2 Sample / metricKey / quality / seq | ✅ 已实现 |
| E.3 Provider 接口（capabilities/start/collect/processes） | ✅ linux + mock + windows（M7）+ replay（五实现齐） |
| G.1 REST（capabilities/metrics/history/processes/layouts/export/agent） | ✅ |
| G.1 REST（M2 追加：process-history / alerts / history-db） | ✅ |
| G.1 REST（M5 追加：ingest / nodes / auth 只读分享） | ✅ |
| G.1 REST（M6 追加：sessions / sessions/replay） | ✅ |
| 2.7 / E.3 会话录制回放（ReplayProvider 五实现齐） | ✅ |
| eBPF 下钻（附录 D.3 语义） | ✅ 探测 + tracefs 计数；attach 类待原生内核 |
| F.3/F.4 FX 特效层（off/subtle/cinematic + overrides） | ✅ FX-01~17 全做；flair 回写与 FX-18~26 Flame Bar（附录 J）待 M9 |
| M6 打包（Docker / systemd / Makefile） | ✅ 就绪；镜像构建待有 docker 验 |
| G.1 WS 帧（hello/subscribe/samples/ping-pong；重连计数） | ✅ |
| G.1 WS `alert` 帧 | ✅（`tools/ws_alert_check.js` 自检） |
| 2.4 Token 鉴权、三级权限 | ✅ Token + 只读分享（过期）；三级权限待 M8+（control 未做） |
| L.2/L.3 Agent 一键快照（compact、Top N、links） | ✅ 骨架 |
| 4 章/B.1-B.4 前端 Token、KPI 卡、表格、状态色 | ✅ 骨架 |
| 4.7 响应式断点、大屏模式 | ✅ 基础 |
| 2.1 采集域：CPU/内存/磁盘/网络/PSI/负载 | ✅（WSL2 实测） |
| hwmon/RAPL/电池 | 有则采，无则能力清单标 unsupported（附录 D.3 语义） |
| GPU（libdrm/nvidia-smi）、NVMe、电池多键 | ✅（WSL2 内 GPU/NVMe 如实 unsupported，附录 D.3） |
| 2.2 每进程归因堆叠（真实历史） | ✅ `/api/v1/process-history` + 前端堆叠面积图 |
| 2.3 告警（分级/持续/静音/基线/人话解释） | ✅ |
| 2.7 本地时序存储 + 自动降采样（7/30 天） | ✅ `internal/model/tdb.go`（零依赖 NDJSON，替代 SQLite） |
| 2.5/2.6 历史回看 UI、mDNS 多机、只读分享 | ✅（M5） |
| F FX-01~17 ✅；J Flame Bar FX-18~26 待 M9；H/I 多网页工作区、K pulse-run | M9–M12 |

## 里程碑位置

- **M1**：采集引擎 ✅（托盘 GUI 未做）；进程树 API ✅
- **M3**：Web 服务 + WS + 基础面板 + 鉴权 ✅
- **M4**：拖拽面板编辑器 + 组件库九类 + 多布局 + 亮/暗主题 ✅
- **M2**：归因堆叠 + 落盘时序库 + 告警 + GPU/NVMe/电池 ✅
- **M5**：多机汇集（push/pull/mDNS）+ 只读分享 + 历史回看 UI ✅
- **M6**：会话录制回放 + eBPF 探测/tracefs 计数 + 打包 + FX 特效层 ✅
- **M7**：Windows provider（PDH/WMI 计数器流/LHM/NVML/电池）✅
- **M8**：安装包 / 服务 / 托盘 / 分发 / 开销专项 ✅
- **M9**：embed 14 类 + B.7 三页 + Flame Bar J + N3/N7/N10/N12/N13/N14/N18/N19 ✅
- **M10**：本地壳多视图（`-shell` 双平台壳 + 四工作区模板 + postMessage 双向 + 护栏）✅（`docs/m10.md`）
- M7 ✅（2026-12-24）→ 下一步：M8（安装包 / 服务 / 托盘 / 分发 / 开销专项）
