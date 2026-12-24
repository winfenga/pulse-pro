# lhm-menu28.ps1: 开 Options 下拉 → EnumWindows 找 owner==main 的下拉 hwnd → SendMessage Down×15/Right/Enter → probe
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Drawing
$src=@'
using System;using System.Runtime.InteropServices;using System.Text;
public class LhkX{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h,out RECT r);
 [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb,IntPtr lp);
 [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h,out uint pid);
 [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h,uint cmd);
 [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h,uint msg,IntPtr w,IntPtr l);
 public delegate bool EnumProc(IntPtr h,IntPtr lp);
 public struct RECT{ public int L,T,R,B; }
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
 public static void Key(IntPtr h,uint vk,int scan,bool ext){
   uint down=1u|((uint)scan<<16)|(ext?0x01000000u:0u);
   uint up=0x40000001u|((uint)scan<<16)|(ext?0x01000000u:0u);
   SendMessage(h,vk==0x12?0x0104u:0x0100u,new IntPtr(vk),new IntPtr(unchecked((int)down)));
   SendMessage(h,vk==0x12?0x0105u:0x0101u,new IntPtr(vk),new IntPtr(unchecked((int)up)));
 }
 public static IntPtr DropHwnd(uint pidLhm,IntPtr main){
   IntPtr found=IntPtr.Zero;
   EnumProc cb=delegate(IntPtr h,IntPtr lp){
     uint pid; GetWindowThreadProcessId(h,out pid);
     if(pid==pidLhm && h!=main){
       RECT r; GetWindowRect(h,out r);
       int w=r.R-r.L, hh=r.B-r.T;
       IntPtr owner=GetWindow(h,4); // GW_OWNER
       if(owner==main && w>100 && hh>100){ found=h; return false; }
     }
     return true;
   };
   EnumWindows(cb,IntPtr.Zero);
   return found;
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
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkX]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkX]::ShowWindow($main,6)|Out-Null; Start-Sleep -Milliseconds 250
[LhkX]::ShowWindow($main,9)|Out-Null; Start-Sleep -Milliseconds 600
[LhkX]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
[LhkX]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkX]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
[LhkX]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 900
$drop=[LhkX]::DropHwnd([uint32]$p.Id,$main)
Write-Host "drop hwnd=$drop fg=$([LhkX]::GetForegroundWindow())"
if($drop -ne [IntPtr]::Zero){
  for($i=0;$i -lt 15;$i++){ [LhkX]::Key($drop,0x28,0x50,$true); Start-Sleep -Milliseconds 80 }
  Start-Sleep -Milliseconds 300
  [LhkX]::Key($drop,0x27,0x4D,$true); Start-Sleep -Milliseconds 600   # Right -> submenu
  $sub=[LhkX]::DropHwnd([uint32]$p.Id,$main)
  Write-Host "after right: drop=$drop sub=$sub"
  $target=if($sub -ne [IntPtr]::Zero -and $sub -ne $drop){ $sub } else { $drop }
  [LhkX]::Key($target,0x0D,0x1C,$false); Start-Sleep -Milliseconds 800   # Enter
}
Start-Sleep -Seconds 1
try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "lhm http=$($r.StatusCode) len=$($r.Content.Length)" }catch{ Write-Host "lhm probe: $($_.Exception.Message)" }