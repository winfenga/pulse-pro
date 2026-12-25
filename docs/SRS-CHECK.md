# Pulse Pro · SRS 逐条核对报告

> 核对时间：2026-12-24 23:31–23:5x (+08:00) · 核对人：lead（DSH agent）
> 基线：HEAD=`5a32d00`（核对轮新增 N1 修复，见 §2）
> M8 复验：2026-12-25 09:3x–11:1x (+08:00) · 基线 HEAD=`25b0b2f`（N4）· 证据 `docs/packaging.md` + HANDOVER §10
> SRS 源：`PulsePro_软件需求规格说明书.docx`（V1.0，sha256:2898f405…）→ UTF-8 提取 `../PulsePro_SRS_extract.md`（1359 行）
> 方法：SRS 全文通读 → 逐条 vs 代码（grep/read 带行号）+ 三运行实例实测（mock :8420 / linux :8421 / windows :8450，capabilities 键清单、WS 自检、`tools/srs-check.sh` 开销测量）+ 既有截图存证（docs/shot-verify-*）
> 约定：✅ 已实现（有证据）· 🔶 部分/骨架 · ❌ 未做 · ⚠ 偏差/超标 · 记录 = 如实登记不造假（口径同 HANDOVER §1）

---

## 0. 结论速览

- **M1–M7 + M13 骨架与 SRS 总体一致**。协议层（附录 G.1/G.2/G.3/G.4）与前端规范（第 4 章 + 附录 B.1–B.6）覆盖度高：G.2 Sample 11 字段、quality 6 值、support 4 级、G.4 默认布局 JSON 与 SRS 样例**逐字一致**（`web/layouts/overview-default.json`）、B.1 CSS Token 全命中（`web/style.css` :root）。
- **本轮核对新发现并修复 1 项（N1）**：linux 能力清单 `cpu.coreN` 键带 /proc/stat 整行余数；样本路径本就正确 → 修复后 caps=sample=16 个干净键（`tools/srs-check.sh` 验证）。
- **M8 已关闭（2026-12-25 复验）**：开销专项（N2）、LICENSE/卸载（N5）、deb/rpm/AppImage/MSI/ZIP 往返、winget/choco/scoop 草案、systemd + SCM 服务、-tray（HANDOVER §8/§10、docs/packaging.md）。
- **剩余缺口按里程碑**：M9/M10（embed 14 类组件 + B.7 单机详情/进程下钻/多机卡片页 + repeat 面板 + ARIA）、M11/M12（pulse-run/tee + cast 协议 + pulse top/why）、M13/M14（agent 全套：query/tools/MCP/agent_token/审计/信封补齐/diagnostics）。
- **零散遗留**（报告 §2 N3–N19）：flair 回写、FX-18~26 Flame Bar（附录 J 全缺）、双轴/单位偏好、虚拟滚动、拓扑悬停、WS capabilities/control_ack/error 帧、Prometheus/PDF 导出、免打扰/桌面通知/脚本钩子、高对比模式、2.1 长尾采集域（NUMA/内存带宽/睿频/C-state/inode/端口监听/每进程网络等）。
- **用户口径偏差已记录**（优先于 SRS 原文）：亮色默认基线、KPI 六卡 + CPU/GPU 分曲线（§1 口径提醒）。

---

## 1. 逐条核对

### 1.1 第 1 章 概述（1.1–1.4）

| 条 | 要求 | 状态 | 证据/备注 |
|---|---|---|---|
| 1.1 | 全维度采集 + 诊断职责 + Web 化 | ✅ | 三 provider 实测键清单（§1.5 表）；告警引擎 + 人话解释；内置 Web/WS |
| 1.2 | 差异点五条 | ✅ | 功耗/温度/GPU/电池/归因全纳入；归因堆叠；局域网；编辑器；告警诊断 |
| 1.3 | 目标用户 | ✅ | 文档性质，无独立实现项 |
| 1.4 | 双平台 x86_64/ARM64、桌面与服务器 | 🔶 | Go 单二进制跨平台 ✅；ARM64 未实测（本机 x86_64）；无桌面走 Web ✅ |

### 1.2 第 2 章 功能需求

**2.1 全维度采集**（域 × 平台，能力清单实测：mock 32 键全 supported；linux 55 键 = 42 supported/6 partial/7 unsupported；windows 64 键 = 20/40/4）

| 采集域 | Linux | Windows | 缺口（记录） |
|---|---|---|---|
| 电力与能耗 | power.cpu.package（RAPL，WSL2 如实 unsupported）、power.gpu.0.watts（libdrm/nvidia-smi）、battery 6 键、power.process.estimate（estimate=true） | LHM CPU 封装功耗 ✅、NVML/NVML 兜底、battery（powercfg + DesignVoltage estimate=true） | 功耗上限与历史（powercap max）❌；电压/电流仅电池电压；系统级电压 ❌ |
| 温度与散热 | cooling.cpu.temp_c（hwmon/coretemp）、cooling.temp.*（NVMe hwmon）、cooling.fan.*（WSL2 如实 unsupported） | cooling.cpu.temp_c（LHM）、gpu.0.temp_c（D3DKMT/LHM partial）、cooling.fan.gpu.rpm（LHM partial） | 主板/芯片组温度 ❌；风扇曲线写入 ❌；节流事件 ❌（ACPI 缺失，D.3） |
| 内存与显存 | memory.total/used(.percent)、process.mem.rss/pss（pss=partial 需 smaps_rollup 权限）、gpu.0.vram.process | + memory.available、gpu.0.vram.committed（Local/Non-Local 口径，E.2） | USS ❌；NUMA ❌；内存带宽 ❌；Swap ❌；PSI 仅 cpu.some（mem/io ❌）；OOM 风险 ❌；显存带宽/泄漏趋势 ❌ |
| CPU | cpu.total.util + cpu.core0..15.util、system.load1 | + cpu.total.clock_mhz（LHM）、每核 util（PDH/WMI） | 每核频率 ❌；上下文切换/软硬中断 ❌；亲和性 ❌；睿频/C-state ❌ |
| 磁盘 | disk.<dev>.read/write.bps + iops（M2 差分）、disk.nvme.model | + disk.model | IO 等待/inode/水位 ❌；IO 队列 ❌；每进程 IO ✅（process.io.*） |
| 网络 | net.<iface>.rx/tx.bps（/proc/net/dev） | PDH/WMI 网卡流 | 连接数/TCP 重传/端口监听 ❌；每进程网络 ❌（win 有 etw 探测键如实 unsupported/partial） |
| GPU | gpu.0.util/vram/temp（libdrm；WSL2 如实 unsupported） | gpu.0.util + engine.<type>.util（PDH GPU Engine）、vram.process、vram.committed | 编解码引擎占用（linux i915 ❌，win ✅）；每进程计算/图形 ❌（仅显存）；多卡 ❌（单卡如实） |
| 其他 | 能力清单本身 ✅、kernelOrBuild ✅、system.uptime_s/process.count ✅ | system.thread.count/processor.queue ✅ | 传感器清单独立视图 🔶（=能力清单）；主板信息（dmidecode）❌；journald 关键事件 ❌ |

**2.2 进程级归因与可视化**

| 条 | 状态 | 证据/备注 |
|---|---|---|
| 进程树多维排序 | 🔶 | 进程表五维排序 ✅（index.html #proc-sort：CPU/RSS/PSS/IO/线程）；**父子树视图 ❌**（ProcessInfo.PPID 在 API，前端平铺） |
| 统一时间轴 | ✅ | range-seg 五档（5min/1h/6h/24h/7d，app.js:831）+ 历史回看卡；**框选缩放/平移 ❌** |
| 进程关联视图 | ✅ | 归因卡 attr-key 下拉（6 键）+ 堆叠图 + estimate=true 标注（index.html:117-125） |
| 堆叠面积图 | ✅ | 真实历史 /api/v1/process-history（§6.11 关闭） |
| 硬件拓扑图 | 🔶 | bigscreen b-topo + FX-13 流光 ✅；**悬停显示实时数值 ❌**（editor.js 仅 animateMotion/SMIL） |
| 热力图 | 🔶 | 每核负载热力 48 桶 ✅（FX-15）；**进程-资源矩阵 ❌** |
| 进程下钻 | ❌ | B.7 进程下钻页未做（点击进程 → 全指标详情） |

**2.3 智能诊断与告警**

| 条 | 状态 | 证据/备注 |
|---|---|---|
| 基线异常检测 | ✅ | 均值+kσ 规则（internal/alerts；启动前如实跳过不猜阈值） |
| 根因下钻 | 🔶 | process.* 归因 ✅；任意告警 → 进程/端口/文件/设备关联 🔶 |
| 人话解释 | ✅ | Alert.Message 模板（:8422 三级实测：▲/⚠/ℹ + 文字 + 持续秒数） |
| 一键取数 | 🔶 | agent/snapshot 手动 ≈ 等价；「异常时自动打包 top/iostat」❌ |
| 分级/静音/持续 N 秒 | ✅ | info/warn/critical + muted 持久化 + sustainedS（实测 3 级 3 条） |
| 免打扰时间段 | ❌ | — |
| 通知：桌面通知/声音/脚本钩子 | ❌ | Web 告警条 ✅；Notification/Audio/hook 无（app.js 无匹配） |

**2.4 局域网 Web 与鉴权**

| 条 | 状态 | 备注 |
|---|---|---|
| 默认 :8420、端口/绑定可配 | ✅ | -addr 默认 **0.0.0.0**:8420；SRS「默认仅本机、主动开放才暴露 LAN」为**口径偏差**（记录 N15） |
| WS 秒级、多客户端 | ✅ | Hub 多 Client；ws_selftest WS_OK（26 键/单键过滤/unsubAck） |
| mDNS pulse.local 免记 IP | 🔶 | `_pulse._tcp.local` 发现+通告 ✅（mdns.go）；pulse.local 字面主机名走系统 mDNS（等价，记录） |
| 反向代理友好（XFF/子路径） | ❌ | 无 X-Forwarded 处理 |
| 随机 Token/默认鉴权/401 | ✅ | 默认随机并打印横幅；require() 401 |
| 三级权限 | ❌ | 仅 read 单级 + 只读分享 token（role:"read"）；可操作/管理员待 M8+（control 未做） |
| HTTPS | ❌ | 无 -tls |
| 只读分享带过期 | ✅ | POST /api/v1/auth（默认 1h）+ 前端分享按钮 |
| 连接状态可视化 | ✅ | Live 脉冲点 + 最后更新 + 重连计数 + 断连横幅（index.html:10-11,35-36） |

**2.5 自定义显示**：编辑器 ✅（12 列吸附/span 3·4·6·8·12/九类组件库/右属性面板/保存·导入·导出·切换·删除，edtest.sh 手验）；多布局 ✅（4 套种子）；主题 ✅ 亮/暗（**custom cssUrl ❌**）；大屏 ✅；**单位偏好（℃/℉、十进制/二进制、W/kW）❌**（layout JSON units 字段在，UI 无转换）。

**2.6 多机汇集**：✅ 全四条（push/pull/mDNS 三源、手动添加、总览页、分钟桶降采样 + TDB node 维度）。

**2.7 历史、导出与会话**：TDB 7/30 天 ✅（raw 7d/agg 30d + 压实 + 索引）；CSV/JSON ✅；**Prometheus ❌、PDF/静态图 ❌**；会话录制回放 ✅（ReplayProvider 五实现齐）；**一键诊断报告 ❌**。

**2.8 本地 GUI 与 CLI**：托盘 ❌（M8）；pulse top / pulse why ❌（M11+）；三端数据一致 ✅（同一后端/同一 API）。

### 1.3 第 3 章 审美调研

依据性章节（无独立实现项）；结论已落入第 4 章定稿（网格/间距/色彩信号/等宽数字/图表选型/动效克制/异常状态完整），实现核对见 §1.4。

### 1.4 第 4 章 + 附录 B（前端规范定稿）

| 条 | 状态 | 证据/备注 |
|---|---|---|
| 4.1/B.2 骨架 | 🔶 | 顶栏 64px/侧栏 256px/主区 max-width 1600px/12 列 gutter 16 ✅；**顶栏全局搜索 ✅（M9 N18：指标/进程/节点/分区，结果跳转+回填回看键）**、权限入口 ❌；侧栏折叠 64px ❌、两级分组 ❌（平铺 11 项）；**第二行 5+3+4 vs B.2 锁定 8+4**（记录 N4） |
| 4.2 间距刻度 | ✅ | --space-1/2/3/4/6/8/12 = 4/8/12/16/24/32/48（style.css:25-26）；圆角 12/8/10 ✅（:27） |
| 4.3 字体 | ✅ | --font-ui/--font-mono、tabular-nums（:56）、字重档位；KPI 36px/800（抽查与截图一致） |
| 4.4/B.1 色彩 | ✅ | B.1 全部变量逐值命中（#0A0E1A/#141A28/#1B2233/#242C3D/#F7F9FC/#8A93A6/#1677FF/#125FCC/#13C2C2/#52C41A/#FAAD14/#F5222D/#33BBEE…）；亮色覆盖层 ✅（:34-36，用户口径默认亮） |
| 4.5/B.3 组件规格 | ✅ | KPI 卡 128px/13px 指标名/变化率芯片/36px 大数字 ✅；**卡内 Sparkline ✅（M9 N18：.kpi-spark 90 点窗口迷你曲线+面积）**；趋势图 320px ✅；进程表粘性表头/行高 ✅、**虚拟滚动 ✅（M9 N13：28px 行高锁 + 可见窗口渲染 + 占位行）**；徽章 10px 圆角/2px 8px 内边距 ✅；Live/最后更新 ✅；Toast（FX-04）✅；筛选条 = 顶栏分段控件 ✅（吸顶 🔶） |
| 4.6/B.5 图表映射 | ✅ | 折线/堆叠/热力/拓扑/条式仪表 ✅、禁 3D/雷达/饼 ✅；**混合单位双轴 ✅（M9 N10：series.axis="r" 独立右刻度 + 右侧刻度文字；单机详情分区一 Fan RPM 右轴实测）**；阈值虚线 ✅（app.js setLineDash）；系列 ≤5 ✅；五档时间范围 ✅ |
| 4.7 响应式 | ✅ | @media 1024/768（style.css:208/212）；大屏模式 ✅（FX-16/17） |
| 4.8 动效与状态 | ✅ | ease/dur 档位 ✅、FX 层 ✅；**骨架屏 ✅（M9 N18：.num.skeleton shimmer，首帧数据到 setKpiNum 撤类）**；空数据/断连/不可用态 ✅；权限不足态 ❌ |
| 4.9 可达性 | 🔶 | 对比度 Token ✅、焦点环 2px ✅、prefers-reduced-motion ✅（:217）、颜色非唯一信号 ✅（图标+文字）；**ARIA ✅（M9 N14：ariaPass 给 card/canvas/nav 补 aria-label+role=img）**、**高对比 ✅（M9 N14：btn-contrast → data-contrast=high Token 覆盖）**；触控 44px ❌（按钮 32px，与 B.3 自身 32px 矛盾，记录） |
| 4.10/B.7 页面级布局 | ✅ | 总览页 ✅（KPI 行 + 曲线/告警 + 全宽堆叠 + 进程表）；编辑器 ✅；大屏 ✅；**单机详情四分区 ✅（M9 N9：功耗散热含 Fan RPM 右轴/计算内存含核 util+used-free/存储网络/多卡 GPU 卡 + 风扇·节流如实缺失标）**、**进程下钻 ✅（M9 N9：左 ppid 进程树 | 右该进程归因曲线 + 贡献占比 + 合成日志流，Top 外如实）**、**多机卡片网格 + 侧滑 384px ✅（M9 N9：node-card 网格 → #node-drawer 汇总 + 该节点 history 图，无历史如实）** |
| 4.11/B.6 布局 JSON | ✅ | overview-default.json 与 G.4 样例**逐字一致**（layoutId/name/version/grid/spanAllowed/theme/units/flair/components 全字段）；**repeat 按节点重复面板 ✅（M9 N10：属性 repeat 1–4 份 colSpan 连续排布）** |
| B.4 状态色语义 | ✅ | 三级色 + ▲/⚠/ℹ + 文字（告警条实测）；不可用 #525B6E Token 在；「红=危险全局唯一」抽查一致 |

### 1.5 第 5 章 非功能（实测，`tools/srs-check.sh` + Get-Process）

| 实例 | CPU（实测窗口） | 常驻内存 | 目标（CPU<2%、内存<80MB） |
|---|---|---|---|
| mock :8420 | 0.2% | 44 MB | ✅ ✅ |
| mock+告警 :8422 | 0.0–0.4% | 48 MB | ✅ ✅ |
| linux :8421（WSL2） | **~95%（≈1 核/16 核机）** | **189 MB（20min 后）** | ⚠ ⚠ |
| windows :8450（原生） | **9.5%**（30s 窗口；2.5h 累计均值 15.9%） | **pulsed.exe 1.7 GB + 8 个常驻 powershell（各 ~60MB，WMI refresher/perfstream）** | ⚠  |

- 归因（记录）：linux 每秒全量枚举 /proc/pid/*（进程表 + smaps_rollup PSS + diskstats/netdev）；Windows WMI 30s refresher + 每实例常驻 powershell 性能流。→ **M8 性能专项**（降采样/按需枚举/复用 refresher）。
- 100ms 高频采样开关 ✅（-interval）；**低资源自动降级 ❌**；渲染 Canvas ✅（app.js drawChart）；带宽：批量帧 ✅、压缩 ❌；隐私零遥测 ✅；鲁棒性 ✅（不可用态/空数据/断连完整）；浏览器兼容 ✅；硬件覆盖 ✅（hwmon/RAPL/NVML/libdrm/LHM/D3DKMT/PSI/powercfg/batteryreport）；权限 ✅（无需 root；PSS 无权限 = partial/permission_denied 如实）。

### 1.6 第 6 章 技术约束

| 条 | 状态 | 备注 |
|---|---|---|
| Go 单二进制 + 内置 HTTP/WS | ✅ | go.mod 零外部依赖（含最小 RFC6455） |
| 数据源全接入 | ✅ | /proc /sys hwmon powercap PSI libdrm nvidia-smi nvme battery；win PDH/WMI/D3DKMT/LHM/NVML/powercfg/etw 探测 |
| 嵌入式时序库（如 SQLite） | ✅ 替代 | NDJSON 小时片 + 5min 聚合 + 保留期 + 分片索引（SRS「如 SQLite」为建议；零依赖口径已记录 HANDOVER §6.5） |
| 前端 Canvas/WebGL + JSON 布局 | ✅ | Canvas ✅；Flame Bar 走 CSS 档（渐变 + background-position 流动），零 WebGL（附录 J ✅ M9） |
| GTK4 / 托盘 + WebView2 | ❌ | M8/M10 |
| 分发：deb/rpm/AppImage/AUR/一键脚本/Docker | ✅ | Docker ✅（7.2MB 镜像验过）/ Makefile ✅ / install.sh ✅；deb/rpm/AppImage 往返 ✅（install→active→healthz→purge/erase 净）；AUR 🔶 草案（packaging/aur/PKGBUILD，WSL 无 pacman 未实测） |
| 分发：MSI/winget/Chocolatey/Scoop/便携 ZIP | ✅ | MSI 往返 ✅（install 0 + RUNNING + healthz + 防火墙；remove 0 + 1060 + 规则 0）；ZIP ✅；winget/choco/scoop 清单草案（hash/ProductCode 已填，release URL 待发布） |
| 开源协议 GPLv3 | ✅ | `LICENSE`（GPL-3.0，34674 B，N5 关闭） |
| 卸载脚本无残留 | ✅ | `uninstall.ps1 [-KeepData]` 实测 + deb postrm / rpm %postun / MSI remove CA（1060 + 规则 0 + 目录 False） |

### 1.7 第 7 章里程碑 + 第 8 章验收

里程碑与 HANDOVER §8 一致（M1–M8 ✅、M9/M10 ⬜、M11/M12 ⬜、M13/M14 🔶 骨架）。

| 验收条（第 8 章） | 状态 | 备注 |
|---|---|---|
| A 同时显示功耗/风扇/温度/每进程显存内存/网络流量 + 不可用态 | 🔶 | 功耗/温度/显存/内存 ✅；风扇 RPM win partial（LHM）；**每进程网络流量 ❌**；不可用态 ✅ |
| B 功耗堆叠占比 + 点击下钻 | 🔶 | 堆叠 ✅；下钻 ❌ |
| C 满载风扇-温度联动 + 节流事件 | 🔶 | 原生 Linux 无此硬件（WSL2 如实）；win LHM 温度 ✅；节流 ❌；联动曲线 WSL 无风扇 🔶 |
| D 手机 pulse.local + 无 Token 拒绝 | 🔶 | mDNS 发现 ✅；401 ✅；WSL NAT 局域网需 portproxy/mirrored（D.5，未做） |
| E 拖拽组合面板 + 刷新仍在 + 跨节点导入 | ✅ | edtest.sh（移 1→3 / span 3→6 / spring / v2 落盘）；导入导出 ✅ |
| F 多机总览 + 大屏流畅 | ✅ | 多机表 ✅（卡片网格偏差见 B.7）；大屏 FX-16/17 ✅ |
| G Token 抽查 + 告警颜色图标文字 + 焦点键盘 | 🔶 | ✅ 主体；ARIA ❌ |
| H 24h 无泄漏 + CPU<2% + pulse top/why | 🔶 | M8 终测：linux 环满 heap 33–56 MB / tick 13–25 ms @1s（1.3–2.5%）✅、win 服务 WS ~67 MB 稳 ✅；top/why ❌（M11/M12） |
| I 断网本地功能全可用 | ✅ | 零遥测零外发 |

### 1.8 附录 D–L

| 附录 | 状态 | 备注 |
|---|---|---|
| D 平台/WSL2 | ✅ | D.3 边界如实（WSL2 GPU/NVMe/电池/PSI 按实测标 unsupported/partial）；D.4 五 provider ✅；D.5 ✅ |
| E 双平台 | ✅ M7 | E.2 映射实测（win 64 键）；E.7 验收 A ✅（同布局跨平台，win editor-game 截图）/ B 🔶（包功耗/风扇/温度/显存 Local 口径 ✅；每进程网络 ❌）/ C ✅（混合节点 + 平台徽章列）/ D ❌（control）/ E ✅（卸载：uninstall.ps1 + 各包脚本，M8） |
| F 特效层 | ✅ | FX-01~17 全做（HANDOVER §0 + shot-verify-fx*）；档位 off/subtle/cinematic ✅（btn-fx）；**F.6 flair 回写布局 JSON ❌**（字段存在且保存往返，UI 改动不回写，N3）；F.4 自动降级 ❌；reduced-motion ✅ |
| G 协议 | ✅ | **G.1 端点**：capabilities/metrics/history/processes/layouts(GET·POST·DELETE)/nodes(GET·POST·DELETE)/sessions(+replay·DELETE)/auth/agent-snapshot ✅；export ✅ csv+json+**prometheus+pdf（M9）**；**control ✅（M9 m9.go：admin+confirm+audit+control_ack）、agent/query ❌、agent/tools ❌（M13/14）**。**WS 帧**：hello/subscribed/unsubscribed/samples/alert/ping-pong ✅；**capabilities 帧/control_ack/error 帧 ✅（M9，N7）**。**G.2** Sample 11 字段/quality 6/support 4/source/estimate/attribution/seq ✅；metricKey 命名 ✅。**G.3** Provider：capabilities/start/stop/Collect(≈subscribe，注释注明)/Processes/ProcessSamples ✅；**read_sensor/control ✅（M9 control）、health ❌**。**G.4** ✅ 逐字 |
| H/I 多网页工作区 | ✅ | **M9**：web_panel 等 5 类（14 类 TYPES）、embed 探测 H.6/allowlist/sandbox/降级链（webview→snapshot）/审计、security.embed 字段、probe/snapshot/image/official 端点 ✅；postMessage 联动 ✅（**M10**：`-shell` 原生壳壳↔web 双向 shell.hello/status/ack/vis + fps/最小化护栏；Linux 全绿，Windows 渲染引擎挂起如实，`docs/m10.md`） |
| J Flame Bar | ✅ | **M9 FX-18~26**：CSS 档 8 预设（flame/magma/energy/embers/liquid/arc/stripes/heat 渐变 + bt-flow 流动）+ FX-26 端点燃烧帽 + J.5 intensity/speed/bindToValue + J.7 组件级 barTexture 三层解析（组件 > 全局 pulse_bartexture > 布局 flair）+ FX 档位门控（off→null / subtle→energy·stripes / cinematic→全）；进程表 CPU 迷你条挂纹理 ✅ |
| K Pulse Cast | ❌ | M11/M12：pulse-run/tee/sink、cast 帧、casts REST、stream/progress 面板、tqdm 解析、stalled、脱敏、K.8 提示词模板 |
| L Agent 数据面 | 🔶 骨架 | snapshot ✅（meta/capabilities/metrics/processes/alerts/casts 占位/history/layouts/links；compact/maxItems ✅）；**scope/fields/sinceSeq ❌、信封 infos/nextCursor/seq ❌、diagnostics/embed 层 ❌、agent_token ❌、审计 ❌、限速 ❌、MCP ❌、CLI ❌**（M14） |

---

## 2. 本轮核对新发现（编号）

| # | 发现 | 处置 |
|---|---|---|
| N1 | `linux.go:242` 能力清单 `cpu.coreN` 键取 `line[3:]`（含 /proc/stat 整行余数 → `cpu.core0 633 4 … 0.util`）；样本路径（Collect 用 f[0]）本就正确 → caps 与 sample 键不一致 | ✅ **已修**（`strings.Fields(line)[0][3:]`）；`tools/srs-check.sh` 验证 caps=sample=16 干净键 |
| N2 | 第 5 章开销超标：linux :8421 ~95% CPU/189MB；win :8450 9.5%/1.7GB + 8×powershell；mock ✅ | ✅ M8 关闭：终测 linux 环满 heap 33–56 MB / tick 1.3–2.5%、win 服务 WS ~67 MB（HANDOVER §10） |
| N3 | F.6 flair 仅运行时切换（btn-fx），不回写布局 JSON（保存往返字段在） | ✅ **M9 关闭**：save() 经 PP.fxState() 回写 level/overrides/barTexture；editor loadLayout → PP.setLayoutFlair 反向注入运行时 |
| N4 | B.2 第二行 5+3+4（功耗 5/温度 3/告警 4）≠ 锁定 8+4；侧栏无折叠/两级分组 | 记录（用户口径：CPU/GPU 分曲线优先） |
| N5 | 无 LICENSE（GPLv3）；无卸载脚本 | ✅ M8 关闭：LICENSE（GPLv3）+ uninstall.ps1 + 各包卸载脚本 |
| N6 | README「SRS 对照」表为 M7 前旧文案（windows/replay 待 M2+、FX 预留、三级权限 M4） | ✅ 本轮已更新 |
| N7 | WS 帧缺 capabilities/control_ack/error（G.1 帧列表）；REST error 信封 ✅ | ✅ **M9 关闭**（server.go WS 帧补齐；control_ack 走 control 路径） |
| N8 | agent 信封缺 infos/nextCursor/seq；snapshot 缺 scope/fields/sinceSeq（L.3/L.6） | 记录 → M13/M14 |
| N9 | B.7 单机详情页（四分区）/进程下钻页/多机卡片网格+侧滑 未做（多机为表格） | ✅ **M9 关闭**（三页全做，截图 shot-m9-detail/drill/nodes） |
| N10 | B.5 混合单位双轴 ❌；2.5 单位偏好 UI ❌；B.6 repeat 面板 ❌ | ✅ **M9 关闭**（双轴 series.axis="r" + 顶栏 units-pref（auto/GB/MB/KB，localStorage pulse_units）+ 属性 repeat 1–4） |
| N11 | 2.3 免打扰时段/桌面通知/声音/脚本钩子 ❌；2.7 Prometheus/PDF/一键诊断报告 ❌ | 记录 → M9/M11 |
| N12 | 拓扑图悬停实时数值 ❌（FX-13 流光 ✅） | ✅ **M9 关闭**（editor.js 拓扑 <title> 逐拍更新实时值 + 无 supported 键如实） |
| N13 | 进程表虚拟滚动 ❌（480px 滚动容器） | ✅ **M9 关闭**（renderProcWindow 可见窗口 + 占位行） |
| N14 | ARIA 标签 ❌；高对比模式 ❌；触控 44px 与 B.3 按钮 32px 为 SRS 内部矛盾（记录） | ✅ **M9 关闭**（ariaPass + data-contrast=high）；44px 矛盾保留记录 |
| N15 | 2.4「默认仅本机访问」vs 实现默认 0.0.0.0（-addr 可配） | 记录（口径偏差） |
| N16 | mock provider platform=linux（hello/caps）——G.2 枚举无 mock，仿 linux 合理 | 记录 |
| N17 | 2.1 长尾域缺口：NUMA/内存带宽/Swap/USS/PSI(mem·io)/OOM/睿频/C-state/上下文切换/软硬中断/IO 等待/inode/水位/端口监听/TCP 重传/每进程网络/编解码(linux)/多卡/主板信息/journald/节流事件/风扇曲线/功耗上限 | 记录（win 侧 engine/etw 探测已如实） |
| N18 | KPI 卡内 Sparkline ❌；顶栏全局搜索 ❌；骨架屏为文本占位 | ✅ **M9 关闭**（.kpi-spark 90 点曲线 + #global-search 下拉 + .num.skeleton shimmer/撤类） |
| N19 | F.4 特效性能自动降级（<24fps）❌ | ✅ **M9 关闭**（fxPerf fpsLoop：<24fps 且布局 autoDegrade → 粒子 120→40、背景 15fps、涟漪关；页脚「降级」标注实测出现） |
| N20 | 开销复测（2026-12-25 接手轮）：linux :8421 总 CPU **161%**（单核，stime≫utime ≈9.5:1）——tracefs `sched_switch` 计数 goroutine 持续扫 `trace_pipe`（实测 107k 上下文切换/s，随系统忙闲浮动，M6 时 87k/s）+ 每拍 /proc 读；N2 终测口径只量 tick EMA（13–25ms），未含常驻 tracefs 扫描；SRS 5 章「默认采集 CPU < 2%」按总口径超标（~80×） | ✅ **已修**（2026-12-25）：`cpuStat()` 顺带解析 `ctxt`，Collect 做差分（source=proc，零后台 goroutine）；总 CPU **161%→1%**；同刻对照 ctxt 128.7k vs tracefs 120.3k/s（vmstat cs 118k 一致）——值语义不变，仅省掉常驻扫描；`tools/n20-*.sh` 验证 |

## 3. 缺口 → 里程碑归属（建议）

- **M8（✅ 2026-12-25 关闭）**：N2 开销专项、N5 LICENSE/卸载、安装包（deb/rpm/AppImage 往返 + AUR 草案、MSI/ZIP 往返 + winget/choco/scoop 草案）、Windows 服务/托盘、systemd、防火墙/自启（E.4）。证据 docs/packaging.md。
- **M9（✅ 2026-12-25 关闭）**：embed 探测 + 组件库 14 类（I.3）、B.7 页面（单机详情/进程下钻/多机卡片侧滑）、N3/N7/N10/N12/N13/N14/N18/N19 顺手项、flair 回写、Flame Bar FX-18~26（附录 J）。N11（免打扰/通知/hook）与 N17 长尾域留 M11+。
- **M10（✅ 2026-12-25 关闭）**：本地壳 WebView 多视图、工作区模板（四模板 = layout+theme+fx+大屏深链；Windows WebView2 纯 syscall / Linux WebKitGTK cgo / H.6 降级；`docs/m10.md` + 坑 31–36）。
- **M11/M12**：cast（K 全套）+ pulse top/why（2.8）。
- **M13/M14**：agent 全套（N8、MCP、agent_token、审计、diagnostics 层）。
- **附录 J**：✅ 并入 M9（CSS 档 8 预设 + FX-26 + J.5/J.7 全字段）。

## 4. 核对证据索引

- 代码：`internal/server/server.go`（路由 :103-122、export :470、agent snapshot :515、WS :589）、`internal/model/model.go`（全结构）、`internal/provider/provider.go`（接口 :22）、`internal/provider/linux.go`（caps :232-259、Collect :408-426）、`internal/provider/windows.go`（fan/etw :290-384）、`web/style.css`（Token :3-29、断点 :208-217）、`web/index.html`（骨架全文）、`web/app.js`（range-seg :831、drawChart :242/:286）、`web/editor.js`（组件库 :14-25、save :575）、`web/layouts/overview-default.json`（G.4 逐字）。
- 运行实例：capabilities 键清单（mock 32 / linux 55 / win 64，含 support 分布）；WS 自检 WS_OK；:8422 三级告警 3 条；`tools/srs-check.sh`（top 5s 窗口 CPU + 键核对）；Get-Process pulsed/powershell。
- 既有截图：`docs/shot-verify-*`（mock/linux 亮暗、M2/M5/M6/M7、FX、编辑器、告警）。
- M8 证据：`docs/packaging.md`（矩阵/哈希/往返/坑清单）、`tools/pkb-deb*.sh`/`pkb-rpm.sh`/`pkb-appimage.sh`/`pkb-wix.ps1`/`pkgicon`、MSI 探针 `C:\Windows\Temp\pp-probe.log`、`dist/msi-{install,remove}.log`。
- M9 证据：`docs/shot-m9-{overview-light,detail,drill,nodes,flame-editor,flame-zoom,contrast}.png`（Sparkline/四分区/双轴右轴/下钻如实/卡片+侧滑/Flame Bar 渐变+燃烧帽/高对比）；`tools/m9-verify.sh`（embed/probe/snapshot/control/audit）、`tools/m9-fe.sh`/`m9-shot2.sh`/`m9-zoom.sh`/`m9-probe.sh`/`m9-dom.sh`（前端验收 + 分区偏移探针）；`tools/reverify.sh`（REST/WS 自检）。
