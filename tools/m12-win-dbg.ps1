# M12 Windows ConPTY debug subset (ASCII only, no BOM needed)
$ErrorActionPreference = "Continue"
$D = "C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro"
$PC = Join-Path $D "pulsecast-m11.exe"
$env:PULSE_CAST_DEBUG = "1"
Write-Host "== E2: child tty =="
& $PC run --no-cast -- $PC tty
Write-Host "== E3: echo via ConPTY =="
$proj = & $PC run --no-cast -- cmd /c "echo hello-proj & ping -n 3 127.0.0.1 >nul" 2>&1 | Out-String
Write-Host ("proj=[" + $proj.Trim() + "]")
Write-Host "== E6: stdin via ConPTY (job, 25s cap) =="
$j = Start-Job { param($pc) "stdin-cn" | & $pc run --no-cast -- cmd /v:on /c "set /p L= & echo GOT=!L!" } -ArgumentList $PC
Wait-Job $j -Timeout 25 | Out-Null
if ($j.State -eq "Running") { Stop-Job $j; Write-Host "E6_HUNG" } else { Receive-Job $j }
Write-Host "== DBG_DONE =="