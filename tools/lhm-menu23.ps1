# lhm-menu23.ps1: 全量清场抢前台（验证 fg）→ Alt→Right×2→Enter → main Descendants invoke Remote Web Server → probe
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;using System.Text;
public class LhkS{
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll")] public static extern int GetWindowText(IntPtr h,StringBuilder s,int n);
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
 public static string Fg(){ StringBuilder t=new StringBuilder(256); IntPtr h=GetForegroundWindow(); GetWindowText(h,t,256); return h.ToString()+"["+t+"]"; }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$childScope=[System.Windows.Automation.TreeScope]::Children
$descScope=[System.Windows.Automation.TreeScope]::Descendants
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
# 清场：最小化所有其他顶层窗（任意进程）
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkS]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 400
[LhkS]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 300
[LhkS]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 700
Write-Host "fg=$([LhkS]::Fg()) main=$main"
# 菜单序列
[LhkS]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkS]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkS]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkS]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 1000
Write-Host "fg after menu=$([LhkS]::Fg())"
$web=$null
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.ProcessId -ne $p.Id){continue}
  $ds=$w.FindAll($descScope,$trueC)
  Write-Host "win $($w.Current.NativeWindowHandle) desc=$($ds.Count)"
  foreach($d in $ds){
    $nm=$d.Current.Name
    if($nm -match 'Remote Web Server'){ $web=$d; Write-Host "HIT [$nm] $($d.Current.ControlType.ProgrammaticName)" }
  }
}
if($web){
  try{ $ip=$web.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE web ok' }catch{ Write-Host "invoke err: $($_.Exception.Message)" }
}else{ Write-Host 'web not found' }
[LhkS]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 400
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }