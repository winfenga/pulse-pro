# lhm-sensors2.ps1: 带父链遍历 LHM data.json，导出 path | Text | Type | Value
$ErrorActionPreference='Stop'
$r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5
$j=$r.Content | ConvertFrom-Json
$lines=New-Object System.Collections.ArrayList
$stack=New-Object System.Collections.Stack
$stack.Push(@{n=$j; p=''})
while($stack.Count -gt 0){
  $it=$stack.Pop()
  $n=$it.n; $path=$it.p
  if($n.Children -and @($n.Children).Count -gt 0){
    foreach($c in @($n.Children)){ $stack.Push(@{n=$c; p="$path/$($c.Text)"}) }
  } else {
    [void]$lines.Add(("{0} | {1} | {2} | {3}" -f $path,$n.Text,$n.Type,$n.Value))
  }
}
$lines -join "`n" | Out-File -Encoding utf8 "C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-sensors-path.txt"
Write-Host "wrote $($lines.Count)"