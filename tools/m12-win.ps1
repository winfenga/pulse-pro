# M12 验收 E（Windows 侧）：ConPTY 承接 / isatty 保持 / 中文与 emoji 不乱码 / 退出码透传
# 用法：pwsh -File tools/m12-win.ps1   （pulsecast-m11.exe = WSL 交叉编译产物，仓库根）
$ErrorActionPreference = "Continue"
$D = "C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro"
$PC = Join-Path $D "pulsecast-m11.exe"
$URL = "http://127.0.0.1:8460"
$TOK = "m11tok"
if (-not (Test-Path $PC)) { Write-Host "NO_EXE"; exit 1 }

Write-Host "== E1: pulsecast tty (wrapper 视角) =="
& $PC tty
Write-Host "== E2: 子进程 isatty（ConPTY 承接 → stdout 应为 true） =="
& $PC run --no-cast -- $PC tty
Write-Host "== E3: 中文+emoji 输出（子进程 stdout+stderr） =="
$direct = & cmd /c "echo 中文emoji-直接 & echo err中文>&2" 2>&1 | Out-String
$proj = & $PC run --no-cast --url $URL --token $TOK --tag win -- cmd /c "echo 中文emoji-投影 & echo err中文>&2" 2>&1 | Out-String
Write-Host ("direct=[" + $direct.Trim() + "]")
Write-Host ("proj  =[" + $proj.Trim() + "]")
Write-Host ("E3_BYTES_EQ=" + (($direct.Trim() -eq $proj.Trim())))
Write-Host "== E4: 退出码透传（cmd /c exit 7） =="
& $PC run --no-cast -- cmd /c "exit 7"
Write-Host "E4_RC=$LASTEXITCODE"
Write-Host "== E5: 非零退出码 130（kill -INT 等价：cmd exit /b 130） =="
& $PC run --no-cast -- cmd /c "exit /b 130"
Write-Host "E5_RC=$LASTEXITCODE"
Write-Host "== E6: stdin 透传（echo x | pulsecast -- cat） =="
"stdin-中文" | & $PC run --no-cast -- cmd /c "set /p L= & echo GOT=!L!"
Write-Host "== E7: cast 上报（Windows platform 到 :8460） =="
& $PC run --url $URL --token $TOK --tag win-emj -- cmd /c "echo 45%|████ | 4.5/10 & echo done"
Start-Sleep -Milliseconds 800
$casts = Invoke-RestMethod "$URL/api/v1/casts?token=$TOK"
$win = $casts.casts | Where-Object { $_.tag -eq "win-emj" }
if ($win) { Write-Host ("E7_CAST platform=" + $win.platform + " exit=" + $win.exitCode + " quality=" + $win.quality + " cmd=" + $win.cmd) }
else { Write-Host "E7_CAST MISSING" }
Write-Host "== E8: 横杠/特殊字符参数（--flag --quote） =="
& $PC run --no-cast -- cmd /c "echo a-b --c ""d e"" & echo rc-ok"
Write-Host "== M12_WIN_DONE =="