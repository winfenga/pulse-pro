# Pulse Pro 提示词模板（随安装包附带，SRS M12 / K.6）

> 用途：AI 助手（与人类）在终端里跑长任务时，用下面的模板把输出投射成 cast，
> 总览页 / 编辑器 stream_panel / progress_panel 实时可见，事后可回放。
> 单二进制 `pulsecast` 提供 `pulse-run` / `pulse-tee` 两个入口（别名 `pcast` / `ptee`）。

## 1. 首选：pulse-run（AI 最易写对）

```bash
pulse-run [--tag NAME] [--node ID] -- <原命令> [参数...]
# 例：
pulse-run --tag build -- make -j8
pulse-run --tag train -- python train.py --epochs 10
pcast -- deploy -- ./deploy.sh          # 别名，省 token
```

- `--` 之后原样透传：退出码、stdin、Ctrl+C、终端行为与原命令一致（K.3/K.4 等价性契约）。
- 参数含空格/横杠/特殊字符原样传递（内部 printf 而非 echo）。
- 同一条命令内 pulse-run / pulse-tee 不得混用超过一个投影入口。

## 2. 需要同时留日志文件：pulse-tee

```bash
<原命令> 2>&1 | pulse-tee -a build.log   # -a 与 tee 追加语义一致
<原命令> 2>&1 | ptee -a build.log        # 别名
```

- 日志文件写失败按策略告警但不阻断主流程（K.6）。

## 3. 配置（cast.toml）

- Linux：`~/.config/pulse/cast.toml`；Windows：`%APPDATA%\Pulse\cast.toml`
- 字段：服务地址、Token、tag 默认值、队列上限、丢弃策略（drop）、脱敏规则（redact）、保留期（keep days）
- 脱敏：命令串按 redact 规则脱后才进 casts / diagnostics（K.6 / L 字段级授权同规则）。

## 4. 看哪里

- 总览/编辑器：`stream_panel`（实时输出流）与 `progress_panel`（K.5 进度推断：verified/heartbeat/inferred 三档质量 + Flame Bar 联动）。
- REST：`GET /api/v1/casts`（列表）/ `GET /api/v1/casts/<id>`（回放帧）/ `?snapshot` / `DELETE`。
- Agent 快照：`casts` 层（castId/tag/PID/进度/quality/exitCode/droppedBytes，不内联原始字节流）。

## 5. 安装包附带

- deb/rpm/AppImage/AUR 与 MSI/ZIP 均把本文件装到 `<prefix>/share/pulse/prompt-templates.md`（见 docs/packaging.md §分发）。