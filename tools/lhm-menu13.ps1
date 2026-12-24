# lhm-menu13.ps1: 内联版：UIA 关 Save 对话框 → Alt→Right×2→Down → invoke Remote Web Server（必要时两次）
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Windows.Forms
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkF{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$childScope=[System.Windows.Automation.TreeScope]::Children
$descScope=[System.Windows.Automation.TreeScope]::Descendants
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
function MainWin{
  foreach($w in $root.FindAll($childScope,$trueC)){
    if($w.Current.ProcessId -eq $p.Id -and $w.Current.NativeWindowHandle -eq $main){ return $w }
  }
  return $null
}
function DescNames($tag){
  $mw=MainWin
  if($null -eq $mw){ Write-Host "${tag}: NO MAIN"; return $null }
  $all=$mw.FindAll($descScope,$trueC)
  Write-Host "${tag}: desc=$($all.Count)"
  return $all
}
# 1) 关 Save Report 对话框
$all=DescNames 'start'
$cancel=$null
foreach($d in $all){ if($d.Current.AutomationId -eq '2'){ $cancel=$d } }
if($cancel){
  try{ $ip=$cancel.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'cancel invoked' }
  catch{ Write-Host "cancel invoke err: $($_.Exception.Message)"; [System.Windows.Forms.SendKeys]::SendWait('{ESC}') }
  Start-Sleep -Milliseconds 700
}else{ Write-Host 'no cancel found' }
DescNames 'afterCancel' | Out-Null
# 2) 开 Options 菜单
[LhkF]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkF]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkF]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkF]::Tap(0x28,0x50); Start-Sleep -Milliseconds 800
$all=DescNames 'afterOpen'
$web=$null
foreach($d in $all){ if($d.Current.Name -match 'Remote Web Server'){ $web=$d; Write-Host "web el: $($d.Current.ControlType.ProgrammaticName) [$($d.Current.Name)]" } }
if($web){
  try{ $ip=$web.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE1 ok' }catch{ Write-Host "invoke1 err: $($_.Exception.Message)" }
  Start-Sleep -Milliseconds 1000
}
[LhkF]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
function Probe($tag){
  try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "${tag} http=$($r.StatusCode) len=$($r.Content.Length)"; return $true }catch{ Write-Host "${tag} probe: $($_.Exception.Message)"; return $false }
}
if(-not (Probe 'p1')){
  [LhkF]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
  [LhkF]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
  [LhkF]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
  [LhkF]::Tap(0x28,0x50); Start-Sleep -Milliseconds 800
  $all=DescNames 'reopen'
  foreach($d in $all){ if($d.Current.Name -match 'Remote Web Server'){ try{ $ip=$d.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE2 ok' }catch{ Write-Host "invoke2 err: $($_.Exception.Message)" } } }
  [LhkF]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
  Start-Sleep -Seconds 1
  Probe 'p2' | Out-Null
}