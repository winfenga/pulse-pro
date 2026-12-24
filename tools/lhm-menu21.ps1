# lhm-menu21.ps1: 无函数内联版：点 Options，dump 新窗 Descendants
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkO{
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool ClientToScreen(IntPtr h,out POINT p);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] public static extern void mouse_event(uint f,uint d,uint da,uint extra,UIntPtr e);
 public struct POINT{ public int X,Y; }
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
[LhkO]::Grab($main)
Start-Sleep -Milliseconds 500
$b=@()
foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id){ $b += $w.Current.NativeWindowHandle } }
[LhkO]::ClickAt($main,73,12)
Start-Sleep -Milliseconds 1000
$nw=@()
foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id -and $b -notcontains $w.Current.NativeWindowHandle){ $nw += $w } }
Write-Host "new=$($nw.Count)"
foreach($w in $nw){
  Write-Host "win $($w.Current.NativeWindowHandle) $($w.Current.ClassName)"
  $ds=$w.FindAll($descScope,$trueC)
  Write-Host "desc=$($ds.Count)"
  foreach($d in $ds){ Write-Host "  $($d.Current.ControlType.ProgrammaticName) [$($d.Current.Name)]" }
}