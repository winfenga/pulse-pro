# lhm-menu15.ps1: 抢前台后 UIA 直点顶栏菜单（File/View/Options）→ 下拉 → Remote Web Server
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkH{
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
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
[LhkH]::Grab($main)
Start-Sleep -Milliseconds 800
function MainWin{ foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id -and $w.Current.NativeWindowHandle -eq $main){ return $w } } return $null }
$mw=MainWin
Write-Host "main found: $($null -ne $mw)"
$all=$mw.FindAll($descScope,$trueC)
Write-Host "desc=$($all.Count)"
$topmenu=$null
foreach($d in $all){
  $ct=$d.Current.ControlType.ProgrammaticName
  $nm=$d.Current.Name
  if($ct -match 'Menu' -or $nm -match '^(File|View|Options|Help)$'){
    Write-Host "  TOPMENU $ct [$nm] id=$($d.Current.AutomationId)"
    if($nm -eq 'Options'){ $topmenu=$d }
  }
}
if($topmenu){
  try{
    $ec=$topmenu.GetCurrentPattern([System.Windows.Automation.ExpandCollapsePattern]); $ec.Expand(); Write-Host 'Options expanded'
  }catch{
    try{ $ip=$topmenu.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'Options invoked' }catch{ Write-Host "options pattern err: $($_.Exception.Message)" }
  }
  Start-Sleep -Milliseconds 900
}
$web=$null
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.ProcessId -ne $p.Id){continue}
  foreach($d in $w.FindAll($descScope,$trueC)){
    if($d.Current.Name -match 'Remote Web Server'){ $web=$d; Write-Host "web el win=$($w.Current.NativeWindowHandle) $($d.Current.ControlType.ProgrammaticName)" }
  }
}
if($web){
  try{ $ip=$web.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE web ok' }catch{ Write-Host "web invoke err: $($_.Exception.Message)" }
}else{ Write-Host 'web not found' }
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }