# lhm-menu29.ps1: 四次宽域捕获（pre/click1/click2/post）定位点击失效原因
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Drawing
Add-Type -AssemblyName UIAutomationClient
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkY{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] public static extern void mouse_event(uint f,uint d,uint da,uint extra,UIntPtr e);
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
 public static void Click(int x,int y){ SetCursorPos(x,y); mouse_event(0x0002,0,0,0,UIntPtr.Zero); mouse_event(0x0004,0,0,0,UIntPtr.Zero); }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
function Cap($name){
  $b=New-Object System.Drawing.Bitmap 1320,900
  $g=[System.Drawing.Graphics]::FromImage($b)
  $g.CopyFromScreen(600,150,0,0,(New-Object System.Drawing.Size 1320,900))
  $g.Dispose()
  $b.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\$name",[System.Drawing.Imaging.ImageFormat]::Png)
  $b.Dispose()
}
foreach($w in $root.FindAll([System.Windows.Automation.TreeScope]::Children,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkY]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkY]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 250
[LhkY]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
[LhkY]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkY]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkY]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkY]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 900
Cap 'lhm-q0.png'
[LhkY]::Click(975,625); Start-Sleep -Milliseconds 900
Cap 'lhm-q1.png'
[LhkY]::Click(1205,625); Start-Sleep -Milliseconds 900
Cap 'lhm-q2.png'
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }
Cap 'lhm-q3.png'