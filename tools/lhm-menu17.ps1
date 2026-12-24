# lhm-menu17.ps1: 鼠标点菜单栏（坐标扫描）开 Options → 下拉窗 UIA invoke Remote Web Server
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkJ{
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h,out RECT r);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] public static extern void mouse_event(uint f,uint d,uint da,uint extra,UIntPtr e);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 public struct RECT{ public int L,T,R,B; }
 public static void Grab(IntPtr h){ ShowWindow(h,6); ShowWindow(h,9); }
 public static void Click(int x,int y){ SetCursorPos(x,y); mouse_event(0x0002,0,0,0,UIntPtr.Zero); mouse_event(0x0004,0,0,0,UIntPtr.Zero); }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$childScope=[System.Windows.Automation.TreeScope]::Children
$descScope=[System.Windows.Automation.TreeScope]::Descendants
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
[LhkJ]::Grab($main)
Start-Sleep -Milliseconds 600
$r=New-Object LhkJ+RECT
[LhkJ]::GetWindowRect($main,[ref]$r)|Out-Null
Write-Host "rect $($r.L),$($r.T) - $($r.R),$($r.B) fg=$([LhkJ]::GetForegroundWindow())"
$base=@()
foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id){ $base += $w.Current.NativeWindowHandle } }
$web=$null
foreach($x in @(50,70,90,110,130,150,170)){
  [LhkJ]::Click($r.L+$x, $r.T+41)
  Start-Sleep -Milliseconds 700
  $new=@()
  foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id -and $base -notcontains $w.Current.NativeWindowHandle){ $new += $w } }
  Write-Host "click x=+$x new windows: $(@($new.Count))"
  if($new.Count -gt 0){
    foreach($w in $new){
      foreach($d in $w.FindAll($descScope,$trueC)){
        Write-Host "  el $($d.Current.ControlType.ProgrammaticName) [$($d.Current.Name)]"
        if($d.Current.Name -match 'Remote Web Server'){ $web=$d }
      }
    }
    if($web){break}
    # 点错菜单（下拉非 Options）：Esc 后继续扫描
    [LhkJ]::Click($r.L+$x, $r.T+41) | Out-Null
    Start-Sleep -Milliseconds 300
  }
}
if($web){
  try{ $ip=$web.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE web ok' }catch{ Write-Host "web invoke err: $($_.Exception.Message)" }
}else{ Write-Host 'web not found' }
Start-Sleep -Seconds 1
try{ $r2=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r2.StatusCode) len=$($r2.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }