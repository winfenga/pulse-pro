# lhm-menu31.ps1: Shell_SystemDim 吞鼠标 → 改 PostMessage 点菜单：下拉 hwnd → 点 Remote Web Server → 子菜单 hwnd → 点 Run → probe
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Drawing
$src=@'
using System;using System.Runtime.InteropServices;using System.Text;
public class LhkAB{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb,IntPtr lp);
 [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h,out uint pid);
 [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h,uint cmd);
 [DllImport("user32.dll")] public static extern int GetClassName(IntPtr h,StringBuilder s,int n);
 [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h,out RECT r);
 [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h,uint msg,IntPtr w,IntPtr l);
 public delegate bool EnumProc(IntPtr h,IntPtr lp);
 public struct RECT{ public int L,T,R,B; }
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
 public static string Cls(IntPtr h){ StringBuilder s=new StringBuilder(256); GetClassName(h,s,256); return s.ToString(); }
 public static RECT R(IntPtr h){ RECT r; GetWindowRect(h,out r); return r; }
 public static void ClickAt(IntPtr h,int x,int y){
   IntPtr l=new IntPtr(unchecked((int)((uint)((y<<16)|x))));
   SendMessage(h,0x0201,new IntPtr(1),l);   // WM_LBUTTONDOWN
   SendMessage(h,0x0202,new IntPtr(1),l);   // WM_LBUTTONUP
 }
 public static System.Collections.ArrayList WinList(uint pidLhm,IntPtr main,string clsPrefix,bool excludeMain){
   System.Collections.ArrayList al=new System.Collections.ArrayList();
   EnumProc cb=delegate(IntPtr h,IntPtr lp){
     uint pid; GetWindowThreadProcessId(h,out pid);
     if(pid==pidLhm){
       string cls=Cls(h);
       if(cls.StartsWith(clsPrefix) && (excludeMain? h!=main : true)){
         RECT r=R(h); int w=r.R-r.L, hh=r.B-r.T;
         if(w>60 && hh>20){ al.Add(h); }
       }
     }
     return true;
   };
   EnumWindows(cb,IntPtr.Zero);
   return al;
 }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
Add-Type -AssemblyName UIAutomationClient
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
foreach($w in $root.FindAll([System.Windows.Automation.TreeScope]::Children,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkAB]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkAB]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 250
[LhkAB]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
# 两次 Esc 清掉遗留菜单状态
[LhkAB]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
[LhkAB]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
[LhkAB]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkAB]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkAB]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkAB]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 900
$drops=[LhkAB]::WinList([uint32]$p.Id,$main,'WindowsForms10',$true)
Write-Host "dropdown candidates: $($drops.Count)"
foreach($h in $drops){ $r=[LhkAB]::R($h); "  drop $h $($r.L),$($r.T) $($r.R-$r.L)x$($r.B-$r.T) cls=$([LhkAB]::Cls($h))" }
if($drops.Count -eq 0){ Write-Host 'no dropdown'; exit }
$drop=$drops[0]
# Remote Web Server 行：q0 量测 screen y≈620、x≈975 → 相对坐标
$r=[LhkAB]::R($drop)
$rx=975-$r.L; $ry=620-$r.T
Write-Host "click parent rel=$rx,$ry"
[LhkAB]::ClickAt($drop,$rx,$ry)
Start-Sleep -Milliseconds 900
$all=[LhkAB]::WinList([uint32]$p.Id,$main,'WindowsForms10',$true)
Write-Host "after parent click: $($all.Count)"
$sub=$null
foreach($h in $all){
  if($h -eq $drop){continue}
  $rc=[LhkAB]::R($h)
  "  sub $h $($rc.L),$($rc.T) $($rc.R-$rc.L)x$($rc.B-$rc.T)"
  if($rc.T -gt 400 -and $rc.L -gt 1000 -and ($rc.B-$rc.T) -lt 200 -and ($rc.R-$rc.L) -lt 400){ $sub=$h }
}
$b0=New-Object System.Drawing.Bitmap 620,400
$g0=[System.Drawing.Graphics]::FromImage($b0)
$g0.CopyFromScreen(1000,500,0,0,(New-Object System.Drawing.Size 620,400))
$g0.Dispose()
$b0.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-m31.png",[System.Drawing.Imaging.ImageFormat]::Png)
$b0.Dispose()
if($sub){
  # Run 行 = 子菜单第一行：相对 y≈11，x≈60
  $r2=[LhkAB]::R($sub)
  [LhkAB]::ClickAt($sub,60,12)
  Write-Host "clicked Run rel=60,12 (sub $($r2.L),$($r2.T))"
}
$b=New-Object System.Drawing.Bitmap 620,400
$g=[System.Drawing.Graphics]::FromImage($b)
$g.CopyFromScreen(1000,500,0,0,(New-Object System.Drawing.Size 620,400))
$g.Dispose()
$b.Save("C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm-m32.png",[System.Drawing.Imaging.ImageFormat]::Png)
$b.Dispose()
Start-Sleep -Seconds 1
try{ $r3=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r3.StatusCode) len=$($r3.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }
