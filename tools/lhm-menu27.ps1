# lhm-menu27.ps1: 键盘全路径：Alt→Right×2→Enter→Down×15→(捕获)→Right→(捕获)→Enter→probe
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Drawing
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkW{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
}
'@
Add-Type -TypeDefinition $src -Language CSharp
Add-Type -AssemblyName UIAutomationClient
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
foreach($w in $root.FindAll([System.Windows.Automation.TreeScope]::Children,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkW]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkW]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 250
[LhkW]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
function Cap($name,$x,$y,$w,$h){
  $b=New-Object System.Drawing.Bitmap $w,$h
  $g=[System.Drawing.Graphics]::FromImage($b)
  $g.CopyFromScreen($x,$y,0,0,(New-Object System.Drawing.Size $w,$h))
  $g.Dispose()
  $b.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\$name",[System.Drawing.Imaging.ImageFormat]::Png)
  $b.Dispose()
}
[LhkW]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkW]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkW]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkW]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 800
for($i=0;$i -lt 15;$i++){ [LhkW]::Tap(0x28,0x50); Start-Sleep -Milliseconds 120 }
Start-Sleep -Milliseconds 400
Cap 'lhm-kb1.png' 700 180 620 800
[LhkW]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 700   # Right -> submenu
Cap 'lhm-kb2.png' 1000 500 620 400
[LhkW]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 800   # Enter -> Run?
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }