# Pulse Pro（硬件透视仪）

按《PulsePro_软件需求规格说明书.docx》V1.0 实施的工程骨架。当前覆盖 **M1（采集引擎核心）+ M3（Web 服务 + WS 推送 + 基础面板 + 鉴权）** 与 **M13 的快照接口**。

## 目录

```
cmd/pulsed/            守护进程入口（单二进制）
internal/model/        统一指标模型（G.2 Sample / metricKey / 能力清单）+ 时序存储
internal/provider/     采集层抽象（E.3）：linux（/proc、/sys、hwmon、powercap、PSI）+ mock（合成）
internal/server/       HTTP + WebSocket 服务（G.1 端点与帧）、最小 RFC6455 实现
web/                   内嵌前端：深色 Token（B.1）、KPI 卡、实时曲线、进程表、能力清单、Agent 快照
web/layouts/           默认布局 JSON（G.4 锁定字段）
```

## 构建与运行（WSL2 / Linux）

```bash
cd pulse-pro
go build -o pulsed ./cmd/pulsed
./pulsed                      # 自动选 provider（Linux → linux）
./pulsed -provider mock       # 合成数据（功耗/温度/GPU 全有）
./pulsed -addr 127.0.0.1:8420 -interval 1000 -token mytoken
```

启动横幅打印带 Token 的 URL；浏览器打开 `http://localhost:8420/?token=...`。
WSL2 内运行时 Windows 浏览器可直接访问 localhost（localhostForwarding，附录 D.5）。

## SRS 对照

| SRS | 状态 |
|---|---|
| G.2 Sample / metricKey / quality / seq | ✅ 已实现 |
| E.3 Provider 接口（capabilities/start/collect/processes） | ✅ linux + mock；windows/replay 待 M2+ |
| G.1 REST（capabilities/metrics/history/processes/layouts/export/agent） | ✅ |
| G.1 WS 帧（hello/subscribe/samples/ping-pong；重连计数） | ✅ |
| 2.4 Token 鉴权、三级权限 | ✅ Token；三级权限 M4 |
| L.2/L.3 Agent 一键快照（compact、Top N、links） | ✅ 骨架 |
| 4 章/B.1-B.4 前端 Token、KPI 卡、表格、状态色 | ✅ 骨架 |
| 4.7 响应式断点、大屏模式 | ✅ 基础 |
| 2.1 采集域：CPU/内存/磁盘/网络/PSI/负载 | ✅（WSL2 实测） |
| hwmon/RAPL/电池 | 有则采，无则能力清单标 unsupported（附录 D.3 语义） |
| GPU/NVML、每进程归因堆叠、SQLite 降采样、eBPF | M2+ |
| F/J 特效层、H/I 多网页工作区、K pulse-run | M4+ |

## 里程碑位置

- **M1**：采集引擎 ✅（托盘 GUI 未做）；进程树 API ✅
- **M3**：Web 服务 + WS + 基础面板 + 鉴权 ✅
- 下一步：M2（GPU/NVML、归因堆叠、SQLite、告警）→ M4（拖拽面板编辑器、视觉规范全量）