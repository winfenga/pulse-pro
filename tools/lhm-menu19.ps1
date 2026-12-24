# lhm-menu19.ps1: 组合拳：抢前台 → Alt→Right×2→Enter 开 Options →（失败则 ClientToScreen 精确点 Options）→ UIA invoke Remote Web Server → probe
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkM{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool ClientToScreen(IntPtr h,out POINT p);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] public static extern void mouse_event(uint f,uint d,uint da,uint extra,UIntPtr e);
 public struct POINT{ public int X,Y; }
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
 public static void Grab(IntPtr h){ ShowWindow(h,6); ShowWindow(h,9); }
 public static void ClickAt(IntPtr h,int cx,int cy){ POINT p; ClientToScreen(h,out p); SetCursorPos(p.X+cx,p.Y+cy); mouse_event(0x0002,0,0,0,UIntPtr.Zero); mouse_event(0x0004,0,0,0,UIntPtr.Zero); }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$childScope=[System.Windows.Automation.TreeScope]::Children
$descScope=[System.Windows.Automation.TreeScope]::Descendants
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
function NewWins($base){
  $nw=@()
  foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id -and $base -notcontains $w.Current.NativeWindowHandle){ $nw += $w } }
  return $nw
}
function BaseHandles(){ $b=@(); foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id){ $b += $w.Current.NativeWindowHandle } } return $b }
function InvokeWeb($wins){
  foreach($w in $wins){
    foreach($d in $w.FindAll($descScope,$trueC)){
      if($d.Current.Name -match 'Remote Web Server'){
        Write-Host "web el: $($d.Current.ControlType.ProgrammaticName) [$($d.Current.Name)]"
        try{ $ip=$d.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE web ok'; return $true }catch{ Write-Host "web invoke err: $($_.Exception.Message)"; return $false }
      }
    }
  }
  return $false
}
[LhkM]::Grab($main)
Start-Sleep -Milliseconds 600
$base=BaseHandles
# 路线 A：键盘
[LhkM]::Tap(0x12,0x38); Start-Sleep -Milliseconds 350
[LhkM]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 200
[LhkM]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 200
[LhkM]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 900
$nw=NewWins $base
Write-Host "route A new windows: $($nw.Count)"
if($nw.Count -eq 0){
  # 路线 B：精确点 Options（客户端坐标 ~ (73,12)，来自 PrintWindow 量测）
  [LhkM]::ClickAt($main,73,12)
  Start-Sleep -Milliseconds 900
  $nw=NewWins $base
  Write-Host "route B(new base after A?) new windows: $($nw.Count)"
  if($nw.Count -eq 0){
    [LhkM]::ClickAt($main,73,12)
    Start-Sleep -Milliseconds 900
    $nw=NewWins (BaseHandles | Where-Object { $_ -ne $main })
    Write-Host "route B2 new windows: $($nw.Count)"
  }
}
$ok=InvokeWeb $nw
if(-not $ok){
  # 下拉可能开了但项不在 Descendants：再全 pid 扫
  $ok=InvokeWeb @($root.FindAll($childScope,$trueC) | Where-Object { $_.Current.ProcessId -eq $p.Id })
}
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }