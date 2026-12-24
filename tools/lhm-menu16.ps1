# lhm-menu16.ps1: SendMessage 菜单键序列（WM_SYSKEYDOWN 不依赖前台）→ 下拉 → invoke Remote Web Server
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkI{
 [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h,uint msg,IntPtr w,IntPtr l);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 const uint WM_SYSKEYDOWN=0x0104, WM_SYSKEYUP=0x0105, WM_KEYDOWN=0x0100, WM_KEYUP=0x0101;
 public static void Key(IntPtr h,uint vk,int scan,bool ext){
   uint down=1u | ((uint)scan<<16) | (ext?0x01000000u:0u);
   uint up=0x40000001u | ((uint)scan<<16) | (ext?0x01000000u:0u);
   SendMessage(h, vk==0x12?WM_SYSKEYDOWN:WM_KEYDOWN, new IntPtr(vk), new IntPtr(unchecked((int)down)));
   SendMessage(h, vk==0x12?WM_SYSKEYUP:WM_KEYUP, new IntPtr(vk), new IntPtr(unchecked((int)up)));
 }
 public static void Grab(IntPtr h){ ShowWindow(h,6); ShowWindow(h,9); }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$childScope=[System.Windows.Automation.TreeScope]::Children
$descScope=[System.Windows.Automation.TreeScope]::Descendants
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
[LhkI]::Grab($main)
Start-Sleep -Milliseconds 600
[LhkI]::Key($main,0x12,0x38,$false)          # Alt
Start-Sleep -Milliseconds 300
[LhkI]::Key($main,0x27,0x4D,$true)           # Right -> View
Start-Sleep -Milliseconds 200
[LhkI]::Key($main,0x27,0x4D,$true)           # Right -> Options
Start-Sleep -Milliseconds 200
[LhkI]::Key($main,0x28,0x50,$true)           # Down -> open
Start-Sleep -Milliseconds 900
$web=$null
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.ProcessId -ne $p.Id){continue}
  Write-Host "win $($w.Current.NativeWindowHandle) $($w.Current.ClassName)"
  foreach($d in $w.FindAll($descScope,$trueC)){
    if($d.Current.Name -match 'Remote Web Server|Options|View|File'){ Write-Host "  el $($d.Current.ControlType.ProgrammaticName) [$($d.Current.Name)]" }
    if($d.Current.Name -match 'Remote Web Server'){ $web=$d }
  }
}
if($web){
  try{ $ip=$web.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE web ok' }catch{ Write-Host "web invoke err: $($_.Exception.Message)" }
}else{ Write-Host 'web not found' }
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }
