# lhm-menu24.ps1: 开 Options 下拉 → PrintWindow 下拉窗存图（人工看坐标）
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Drawing
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkT{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h,IntPtr hdc,uint flags);
 [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h,out RECT r);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 public struct RECT{ public int L,T,R,B; }
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$childScope=[System.Windows.Automation.TreeScope]::Children
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkT]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkT]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 250
[LhkT]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
Write-Host "fg=$([LhkT]::GetForegroundWindow()) main=$main"
$base=@()
foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id){ $base += $w.Current.NativeWindowHandle } }
[LhkT]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkT]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkT]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkT]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 1000
$drop=$null
foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id -and $base -notcontains $w.Current.NativeWindowHandle){ $drop=$w; Write-Host "drop win $($w.Current.NativeWindowHandle) $($w.Current.ClassName)" } }
if($drop -eq $null){ Write-Host 'no dropdown window'; exit }
$h=[IntPtr]$drop.Current.NativeWindowHandle
$r=New-Object LhkT+RECT
[LhkT]::GetWindowRect($h,[ref]$r)|Out-Null
$ww=$r.R-$r.L; $hh=$r.B-$r.T
Write-Host "drop rect $($r.L),$($r.T) ${ww}x${hh}"
$bmp=New-Object System.Drawing.Bitmap ($ww*2),($hh*2)
$g=[System.Drawing.Graphics]::FromImage($bmp)
$hdc=$g.GetHdc()
[LhkT]::PrintWindow($h,$hdc,1)|Out-Null
$g.ReleaseHdc($hdc); $g.Dispose()
$out="C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-drop.png"
$bmp.Save($out,[System.Drawing.Imaging.ImageFormat]::Png); $bmp.Dispose()
Write-Host "saved $out"