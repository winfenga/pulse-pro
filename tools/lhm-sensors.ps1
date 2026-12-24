# lhm-sensors.ps1: 遍历 LHM /data.json 树，导出叶子传感器名/值
$ErrorActionPreference='Stop'
$r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5
$j=$r.Content | ConvertFrom-Json
$leaves=New-Object System.Collections.ArrayList
$stack=New-Object System.Collections.Stack
$stack.Push($j)
while($stack.Count -gt 0){
  $n=$stack.Pop()
  if($n.Children -and @($n.Children).Count -gt 0){
    foreach($c in @($n.Children)){ $stack.Push($c) }
  } else {
    [void]$leaves.Add($n)
  }
}
$lines=@("leaves: $($leaves.Count)")
foreach($s in $leaves){
  $lines += ("[{0}] v={1} min={2} max={3} type={4} hw={5}" -f $s.Text,$s.Value,$s.Min,$s.Max,$s.Type,$s.HardwareId)
}
$lines -join "`n" | Out-File -Encoding utf8 "C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-sensors.txt"
Write-Host "wrote $($leaves.Count) leaves"
$lines | Select-Object -First 40