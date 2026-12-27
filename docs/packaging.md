# Pulse Pro · 打包分发与卸载（M8 N4）

> 核对时间：2026-12-25 09:3x–11:10 (+08:00) · 基线：HEAD=`cef4719`（M8 N3）+ N4 提交
> 约定同 HANDOVER §1：✅ 实测有证据 · 🔶 部分/草案 · 记录 = 如实登记不造假。
> 复跑脚本：`tools/pkb-deb*.sh` / `tools/pkb-rpm.sh` / `tools/pkb-appimage.sh`（WSL 内）+ `tools/pkb-wix.ps1`（Windows）+ `tools/pkgicon`（图标生成，Go stdlib）。

---

## 0. 矩阵速览

| 形态 | 产物 | 大小 (B) | sha256 | 往返验证 | 构建脚本 |
|---|---|---|---|---|---|
| deb | `dist/pulse-pro_0.8.0_amd64.deb` | 2683860 | `AD46B2854AF8879303455CA39537381E0EBDDDBC6D50EC231569F50C85BE40D2` | ✅ install→enabled+active→healthz→remove→purge 净 | `tools/pkb-deb*.sh` |
| rpm | `packaging/rpm/RPMS/x86_64/pulse-pro-0.8.0-1.x86_64.rpm` | 2689351 | `4638CA2791457F75F81A6715628EAB3D1CFE06A9E2C82F77D8DF05CDE91E3061` | ✅ install→enabled+active→healthz→erase 净 | `tools/pkb-rpm.sh` |
| AppImage | `dist/Pulse-Pro-0.8.0-x86_64.AppImage` | 3368128 | `A82BBF344B3448174D2927E31B0EDF5CE7081B2B7726100C8597A46EED45A559` | ✅ TOOL_OK + `--appimage-extract` + :8461 healthz ok | `tools/pkb-appimage.sh` |
| AUR | `packaging/aur/PKGBUILD` | — | — | 🔶 草案（WSL 无 pacman，未实测） | 手写 |
| Windows MSI | `dist/pulse-pro-0.8.0-x64.msi` | 6406144 | `7812B08B22CEB8EBFFD81F854A6A1D46BF4EDBDF2D8E6CFD0FAAD1AC1A57AFE9` | ✅ install 0 + RUNNING + healthz + 防火墙；remove 0 + 1060 + 规则 0 + 目录净 | `tools/pkb-wix.ps1` |
| 便携 ZIP | `dist/pulse-pro-0.8.0-win-x64.zip` | 6378396 | `A159C1B190635A7341C1516EAAA432235CFEC0139CA3F14F48C42EFE5D880D` | ✅ 解包即根级 `pulsed.exe`/`LICENSE`/`README.md`/`uninstall.ps1` | `tools/pkb-zip*`（dist/win-zip 暂存） |
| winget | `packaging/winget/pulse-pro.yaml` | — | — | 🔶 清单草案（InstallerSha256/ProductCode 已填；release URL 待发布） | 手写 |
| Chocolatey | `packaging/choco/pulse-pro.nuspec` + `tools/chocolatey{Install,Uninstall}.ps1` | — | — | 🔶 草案（同一 MSI 资产；`choco pack` 未跑） | 手写 |
| Scoop | `packaging/scoop/pulse-pro.json` | — | — | 🔶 草案（ZIP hash 已填；`checkver/autoupdate` 待 release） | 手写 |
| systemd | `packaging/deb/etc/systemd/system/pulsed.service`（deb/rpm 共用） | — | — | ✅ deb/rpm 往返均 enabled+active | 随包 |
| Windows 服务 | MSI deferred CA（`sc.exe create/start/stop/delete`） | — | — | ✅ 见 §3 | 随 MSI |
| 托盘 | `pulsed.exe -tray`（MSI 开始菜单快捷方式） | — | — | ✅ :8450 实例 6552 常驻（61 MB） | 随二进制 |
| LICENSE | `LICENSE`（GPL-3.0，34674 B） | — | — | ✅ N5 关闭 | — |
| 卸载 | `uninstall.ps1 [-KeepData]` + 各包脚本 | — | — | ✅ 见 §5 | 手写 |

MSI ProductCode：`{FDB056FB-3C6A-4597-BF60-889560AD1F4C}`（winget manifest 用）。

---

## 1. Linux 三包往返（WSL Ubuntu 26.04）

- **deb**：`dpkg -i` → `systemctl is-enabled pulse` + `is-active` ✅ → `curl :8420/healthz` ok → `apt remove -r` → `purge` 后 `/opt/pulse-pro`、`/usr/bin/pulsed`、`/var/lib/pulse`、pulse 用户净。
  坑：drvfs 目录恒 777 → dpkg-deb 报 203/EXEC 类错误 → **/tmp（ext4）暂存构建 + chmod 755**；control 文件需尾换行（`tools/pkgfix.sh` 补，write 工具去尾换行）。
- **rpm**：`rpm -ivh` → enabled+active → healthz ok → `rpm -e` 净。
  坑：Ubuntu 的 rpm db 无 glibc/dash 依赖 → `--nodeps`；`%systemd_*` 宏缺失 → spec 内**显式脚本片段**；旧包残留 → `--noscripts` 兜底。
- **AppImage**：`appimagetool`（continuous 构建）→ TOOL_OK → `--appimage-extract` 解包结构核对 → 解包实例 :8461 healthz ok。
  坑：`.desktop` 必须在 **AppDir 根**；`AppDir/*.png` 硬要求（无 PIL → `tools/pkgicon` 用 Go stdlib 生成 256px png）；运行需 libfuse2（已装）。

## 2. Windows ZIP / MSI

- **ZIP**：根级四文件（见 §0）；解压后 `pulsed.exe -addr :PORT` 即跑（N3 起便携形态）。
- **MSI**（WiX v3.11，`packaging/wix/pulse-pro.wxs` + `tools/pkb-wix.ps1`）往返证据（11:08 轮）：
  - install：`msiexec /i /qn` exit **0**；`healthz` = `{"seq":20,"status":"ok"}`；`sc query PulsePro` = **STATE 4 RUNNING (STOPPABLE, NOT_PAUSABLE, ACCEPTS_SHUTDOWN)**；防火墙规则 1 条 enabled；探针 CA 落盘 `C:\Windows\Temp\pp-probe.log`：RUNNING + 规则明细（TCP 8420 allow，in）。
  - remove：`msiexec /x /qn` exit **0**；`sc query` = **1060 未安装**；防火墙规则 **0**；`C:\Program Files\PulsePro\pulsed.exe` **False**；探针：1060 + 「没有与指定标准相匹配的规则」。
  - 服务参数：`-service -addr 0.0.0.0:8420 -token demo1234 -data C:\ProgramData\Pulse`（LocalSystem，AUTO_START）；`sc qc` 探针存证 BINARY_PATH_NAME 引号正确。
  - **WiX/MSI 坑清单（实测）**：
    1. `ServiceInstall` 表行被 `InstallServices` 5ms 空转跳过、`StartServices` 1920/30s → 改 **sc.exe deferred CA**（确定性）。
    2. remove 轮 `RemoveFile` 先删 INSTALLDIR → `Directory="INSTALLDIR"` 的 CA cwd 失效 → CreateProcess 失败 **Note 1721** → CA 工作目录改 `ProgramFiles64Folder`（两轮恒在且必被发射）。
    3. 内置 `SystemFolder` 仅被 CA 引用时 light 不发射目录行 → **LGHT0094**；`ExeCommand` 必须配 Directory/FileKey/BinaryKey/Property → **CNDL0037**。
    4. `CustomAction.Target` 列 ≤255 → 探针命令过长 **ICE03** warning。
    5. deferred CA 须在 `InstallInitialize→InstallFinalize` 窗口内（ICE77）；`LGHT0176` 要求 Before/After 单向链。
    6. `netsh advfirewall firewall show/delete rule name=` **精确匹配**（`Pulse*` 不展开）；删除语法是 `delete rule name=...`（不是 `add rule ... delete`）。
    7. drvfs 上 candle 的 `.wixobj` 对 light 可见性flaky（LGHT0103）→ `-out $env:TEMP\pp.wixobj`；light 按**自身 cwd** 解析 File Source → Push-Location 到 wxs 目录。
    8. **PS 5.1 读无 BOM UTF-8 按 ANSI/GBK**：中文注释第二字节吞换行 → 下一行被并进注释（`$P` 全空教训）→ 所有 .ps1 注释 ASCII。
    9. `Return="ignore"` 吞 CA 真实输出 → 探针 CA 写 Temp 文件存证。

## 3. 服务与托盘（N3，`cef4719`）

- **Windows 服务**：26H2 raw syscall 序列被 SCM 整体孤儿化 → **`x/sys/windows/svc` v0.51.0** 重写（`pulseHandler.Execute`：Running + AcceptStop|Shutdown；Stop/Shutdown → close stopCh → runMain extStop；返回后 StopPending+Stopped）。验证：accepted=5 / STOPPABLE / stop→STOPPED / handler cmd=1 / svcRun 干净 / exit 0；`svcRun` 1063 → 前台回落。svcLog → `<dataDir>/pulse-svc.log`（LocalSystem 写不了 os.TempDir）。
  记录：stop 22s（runMain 内 ~21s，其中 ~12s 未归因）。
- **systemd**（linux）：deb/rpm 包内 `pulsed.service`（`/opt/pulse-pro` + `/usr/bin/pulsed` 符号链接 + `/var/lib/pulse` + pulse 用户）；往返 enabled+active ✅。
- **托盘**：`-tray`；验证实例 :8450（PID 6552，WS 61 MB）常驻。MSI 开始菜单快捷方式 `Pulse Pro (tray)`。

## 4. 开销专项终测（N2 关闭）

- linux 环满实例（:8425 `-debug`）：stats 环 heap **33–56 MB**；tick **13–25 ms @1s**（≈1.3–2.5% 单核）✅（SRS 目标 CPU<2%、内存<80MB）。
- Windows 服务形态：WS 稳定 **~67 MB**（此前 1.8 GB = 环增长 + GC 未跑瞬态，记录）。
- 托盘 233 MB（含 UI/debug 口径，如实）。
- 24 个 powershell 孤儿 = kill 重启残留（N2 的 Stop 仅干净 stop 回收，记录）。

## 5. 卸载与残留（E.4 / 验收 E）

- `uninstall.ps1 [-KeepData]`：服务 → 自启快捷方式 → 防火墙规则（`Pulse Pro*` 逐条）→ 数据目录（`~/.local/share/pulse`、`%LOCALAPPDATA%\Pulse`、`%ProgramData%\Pulse`）→ PATH 上 `pulsed.exe` 兜底。实测跑通（`uninstall done`）。
- deb `postrm`（purge 清用户/目录）、rpm `%postun`、MSI remove CA（stop+delete 服务、删防火墙规则）、ZIP 即 `uninstall.ps1`。
- MSI 往返后实测：服务 1060 / 规则 0 / 安装目录 False ✅。

## 6. 复跑

```bash
# WSL 内（deb/rpm/AppImage）：
bash /mnt/c/.../pulse-pro/tools/pkb-deb.sh   # 及 pkb-deb2 / pkb-rpm / pkb-appimage
# Windows（MSI + ZIP 核对）：
powershell -NoProfile -ExecutionPolicy Bypass -File <pulse-pro>\tools\pkb-wix.ps1
```

## 7. 提示词模板随包附带（M12 / K.6）

- 源文件：`docs/prompt-templates.md`（pulse-run / pulse-tee / pcast / ptee 模板 + cast.toml 配置 + 看哪里）。
- deb：`/usr/share/pulse/prompt-templates.md`（pkb-deb.sh）；rpm：同路径（spec %install/%files）。
- AppImage：`usr/share/pulse/prompt-templates.md`（pkb-appimage.sh）。
- MSI：BinariesComp 内 `PromptTpl`（INSTALLDIR）。
- ZIP/便携：随根级文件分发（与 LICENSE 同列）。
