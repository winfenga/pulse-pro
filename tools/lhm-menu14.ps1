# lhm-menu14.ps1: 干净重启 LHM（config web=False）→ 开 Options 菜单 → invoke Remote Web Server 一次 → probe
$ErrorActionPreference='Stop'
$d="C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm"
$cfg="$d\LibreHardwareMonitor.config"
# 1) 停 LHM + 写 config web=False（避免首次 toggle 成 False 空转）
Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 2
$xml=[xml](Get-Content $cfg -Raw)
$node=$xml.configuration.appSettings.add | Where-Object { $_.key -eq 'runWebServerMenuItem' }
$node.value='False'
$xml.Save($cfg)
Get-Content $cfg
Start-Process "$d\LibreHardwareMonitor.exe" -WorkingDirectory $d
Start-Sleep -Seconds 12
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkG{
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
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
# 抢前台：最小化其他窗 → LHM 最小化+还原
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.ProcessId -eq $p.Id -and $w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0){ [LhkG]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkG]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 300
[LhkG]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
# 开 Options 菜单
[LhkG]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkG]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkG]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkG]::Tap(0x28,0x50); Start-Sleep -Milliseconds 800
$web=$null
foreach($w in $root.FindAll($childScope,$trueC)){
  if($w.Current.ProcessId -ne $p.Id){continue}
  foreach($d2 in $w.FindAll($descScope,$trueC)){
    if($d2.Current.Name -match 'Remote Web Server'){ $web=$d2; Write-Host "web el in win $($w.Current.NativeWindowHandle): $($d2.Current.ControlType.ProgrammaticName)" }
  }
}
if($web){
  try{ $ip=$web.GetCurrentPattern([System.Windows.Automation.InvokePattern]); $ip.Invoke(); Write-Host 'INVOKE ok' }catch{ Write-Host "invoke err: $($_.Exception.Message)" }
}else{ Write-Host 'web item not found' }
[LhkG]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }