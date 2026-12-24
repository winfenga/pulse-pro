# lhm-menu25.ps1: 单进程连续：抢前台→开 Options→点 Remote Web Server→点 Run→probe+存证
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Drawing
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkV{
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
$childScope=[System.Windows.Automation.TreeScope]::Children
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkV]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkV]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 250
[LhkV]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
[LhkV]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkV]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkV]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkV]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 900
$b0=New-Object System.Drawing.Bitmap 620,800
$g0=[System.Drawing.Graphics]::FromImage($b0)
$g0.CopyFromScreen(700,180,0,0,(New-Object System.Drawing.Size 620,800))
$g0.Dispose()
$b0.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-pre-click.png",[System.Drawing.Imaging.ImageFormat]::Png)
$b0.Dispose()
[LhkV]::Click(975,625); Start-Sleep -Milliseconds 800
$b1=New-Object System.Drawing.Bitmap 620,400
$g1=[System.Drawing.Graphics]::FromImage($b1)
$g1.CopyFromScreen(1000,500,0,0,(New-Object System.Drawing.Size 620,400))
$g1.Dispose()
$b1.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-mid.png",[System.Drawing.Imaging.ImageFormat]::Png)
$b1.Dispose()
[LhkV]::Click(1205,625); Start-Sleep -Milliseconds 800
$b=New-Object System.Drawing.Bitmap 400,260
$g=[System.Drawing.Graphics]::FromImage($b)
$g.CopyFromScreen(1080,540,0,0,(New-Object System.Drawing.Size 400,260))
$g.Dispose()
$b.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-sub2.png",[System.Drawing.Imaging.ImageFormat]::Png)
$b.Dispose()
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }
