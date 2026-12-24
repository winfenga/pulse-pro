# lhm-menu20.ps1: 点 Options 两次，每步后 dump 新窗与 Descendants（看清下拉结构）
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$src=@'
using System;using System.Runtime.InteropServices;
public class LhkN{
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
function Handles(){ $b=@(); foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id){ $b += $w.Current.NativeWindowHandle } } return $b }
function DumpNew($base,$tag){
  $nw=@()
  foreach($w in $root.FindAll($childScope,$trueC)){ if($w.Current.ProcessId -eq $p.Id -and $base -notcontains $w.Current.NativeWindowHandle){ $nw += $w } }
  Write-Host "$tag new=$($nw.Count)"
  foreach($w in $nw){
    Write-Host "  win $($w.Current.NativeWindowHandle) $($w.Current.ClassName)"
    $ds=$w.FindAll($descScope,$trueC)
    Write-Host "    desc=$($ds.Count)"
    foreach($d in $ds){ Write-Host "      $($d.Current.ControlType.ProgrammaticName) [$($d.Current.Name)]" }
  }
  return $nw
}
[LhkN]::Grab($main)
Start-Sleep -Milliseconds 500
$b1=Handles()
[LhkN]::ClickAt($main,73,12); Start-Sleep -Milliseconds 900
$w1=DumpNew $b1 'click1'
if($w1.Count -eq 0){
  [LhkN]::ClickAt($main,73,12); Start-Sleep -Milliseconds 900
  $w2=DumpNew $b1 'click2'
}