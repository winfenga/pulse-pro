# Pulse Pro（硬件透视仪）

单二进制系统监控守护进程 + 内嵌 Web 面板。纯 Go 实现（第三方依赖仅 `golang.org/x/sys`），采集 → REST/WebSocket → 前端面板全链路自带，落盘时序库、告警、多机汇集、会话录制回放、MCP/Agent 接口一应俱全。

![总览面板](docs/shot-overview-light.png)

## 特性

- **采集**：CPU/内存/磁盘/网络/PSI/负载、GPU 利用率与显存（NVIDIA：NVML + `nvidia-smi` 兜底，AMD：libdrm）、NVMe、电池、CPU/GPU 功耗与温度（RAPL/LHM/hwmon，有则采、无则能力清单如实标 `unsupported`，缺失值不补 0）
- **实时**：REST（`/api/v1/*`）+ WebSocket 帧协议（hello/subscribe/samples/ping-pong），KPI 卡、实时曲线、每进程归因堆叠图、进程表、能力清单
- **面板**：拖拽式面板编辑器（12 列吸附网格、组件库、多布局）、亮/暗主题、大屏模式、FX 特效层（涟漪/拓扑流光/热力/翻页/屏保等 26 项）
- **告警**：阈值 + 基线（均值+kσ）规则、持续判定、info/warn/critical 分级、静音、人话解释
- **历史**：零依赖落盘时序库（NDJSON 小时分片 + 索引，10 分钟后压成 5 分钟聚合桶；raw 7 天 / agg 30 天保留期），历史回看 UI
- **多机**：push（leaf → hub）/ pull / mDNS 三源汇集，分钟桶降采样，只读分享 token（带过期）
- **录制回放**：会话 NDJSON 录制，`ReplayProvider` 按原始时间轴回放（Provider 五实现：linux/windows/mock/replay + 合成）
- **eBPF 探测**：bpf(2)/BTF/tracefs 三键探测，tracefs 计数出 `ebpf.sched_switch.per_s` 样本
- **cast**：`pulsecast` 终端承接客户端（openpty/ConPTY + 脱敏 + 有界队列），pulsed `top`/`why` 命令
- **Agent/MCP**：`/api/v1/agent/snapshot`（scope/fields/cursor 信封、audit 落盘）+ `/api/v1/mcp` JSON-RPC（8 工具 / 3 resources）
- **本地壳**：`pulsed -shell` 原生窗口承载 Web UI（Windows WebView2 纯 syscall / Linux WebKitGTK cgo；引擎缺失如实降级）
- **打包**：Makefile / Docker 多阶段镜像 / systemd / deb / rpm / AppImage / MSI

## 快速开始

```bash
go build -o pulsed ./cmd/pulsed   # 或 make check && VERSION=v0.1.0 make build

./pulsed                          # 自动选 provider（Linux/Windows 原生采集）
./pulsed -provider mock           # 合成数据（功耗/温度/GPU 全有，适合演示）
./pulsed -addr 127.0.0.1:8420 -interval 1000 -token mytoken
```

启动横幅打印带 Token 的 URL，浏览器打开 `http://localhost:8420/?token=...`。

常用开关：`-alerts rules.json`（自定义告警规则）、`-history=false`（关落盘库）、`-record` / `-provider replay -session <ndjson>`（录制回放）、`-shell`（本地壳）、`-peer <hub> -peer-token <tok>`（多机 leaf）。

## 平台支持

| 平台 | 采集 | 本地壳 |
|---|---|---|
| Linux | /proc、/sys、hwmon、powercap(RAPL)、PSI、libdrm/nvidia-smi GPU、NVMe、电池 | WebKitGTK（cgo，需 webkit2gtk-4.1/gtk+-3.0 开发头） |
| Windows | PDH、WMI 性能计数器流、D3DKMT、LHM、NVML、电池 | WebView2（纯 syscall，无 cgo） |
| 任意 | `mock` provider（合成数据） | 引擎缺失时降级默认浏览器 |

## 目录结构

```
cmd/pulsed/        守护进程入口（单二进制；-shell/-record/agent/top/why 等子命令）
cmd/pulsecast/     cast 终端承接客户端
internal/model/    统一指标模型（Sample/metricKey/能力清单）+ 落盘时序库 + 会话录制
internal/provider/ 采集层：linux / windows / mock / replay
internal/alerts/   告警引擎
internal/cluster/  多机汇集（push/pull/mDNS）
internal/server/   HTTP + WebSocket（最小 RFC6455 实现）
internal/casts/    cast 存储/REST/WS
web/               内嵌前端（go:embed）：面板、编辑器、布局 JSON
tools/             自检与存证脚本
docs/              SRS 核对报告、打包文档、截图存证
```

## 文档

- `HANDOVER.kb` — 交接清单：状态、坑、复跑命令、遗留（接手先读）
- `docs/SRS-CHECK.md` — 需求规格逐条核对报告
- `docs/m10.md` / `docs/packaging.md` — 本地壳与打包细节

## License

[MIT](LICENSE)