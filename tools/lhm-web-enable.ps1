# lhm-web-enable.ps1：LHM Remote Web Server 一键启用（0.9.6 菜单路径，坑 23/24）。
# 步骤：① config runWebServerMenuItem=False（toggle parity，保证点一次=开）
#       ② 起 LHM → 清场抢前台 → Alt→Right×2→Enter 开 Options 下拉
#       ③ EnumWindows 找 owner==main 的下拉/子菜单 hwnd → SendMessage 点 Remote Web Server → Run
#       ④ probe /data.json；失败重试一轮菜单。结束打印 http 状态与 config 值。
$ErrorActionPreference='Stop'
$d="C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\tools\lhm"
$cfg="$d\LibreHardwareMonitor.config"
$src=@'
using System;using System.Runtime.InteropServices;using System.Text;
public class LhkWB{
 [DllImport("user32.dll")] public static extern void keybd_event(byte vk,byte scan,uint flags,UIntPtr extra);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h,int c);
 [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb,IntPtr lp);
 [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h,out uint pid);
 [DllImport("user32.dll")] public static extern int GetClassName(IntPtr h,StringBuilder s,int n);
 [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h,out RECT r);
 [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h,uint cmd);
 [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h,uint msg,IntPtr w,IntPtr l);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
 [DllImport("user32.dll")] public static extern bool AttachThreadInput(uint a,uint b,bool at);
 [DllImport("kernel32.dll")] public static extern uint GetCurrentThreadId();
 public delegate bool EnumProc(IntPtr h,IntPtr lp);
 public struct RECT{ public int L,T,R,B; }
 public static void Tap(byte vk,byte scan){ keybd_event(vk,scan,0,UIntPtr.Zero); keybd_event(vk,scan,2,UIntPtr.Zero);}
 public static bool GrabRetry(IntPtr main){
   for(int i=0;i<4;i++){
     IntPtr fg=GetForegroundWindow();
     if(fg==main) return true;
     // SearchHost 的 CoreWindow 常占 fg 且 topmost：直接隐藏
     try{
       uint pidT2; GetWindowThreadProcessId(fg,out pidT2);
       string pn=System.Diagnostics.Process.GetProcessById((int)pidT2).ProcessName;
       // SearchHost/开始菜单/安全中心 等壳窗常占 fg：直接隐藏
       if(pn=="SearchHost" || pn=="StartMenuExperienceHost" || pn=="PickerHost") ShowWindow(fg,0);
       else if(fg!=IntPtr.Zero) ShowWindow(fg,6);
     }catch{ if(fg!=IntPtr.Zero) ShowWindow(fg,6); }
     ShowWindow(main,6); ShowWindow(main,9);
     if(fg!=IntPtr.Zero){
       uint pidT; uint fgt=GetWindowThreadProcessId(fg,out pidT);
       uint myt=GetCurrentThreadId();
       AttachThreadInput(myt,fgt,true);
       SetForegroundWindow(main);
       AttachThreadInput(myt,fgt,false);
     }
     System.Threading.Thread.Sleep(400);
   }
   return GetForegroundWindow()==main;
 }
 public static void ClickAt(IntPtr h,int x,int y){ IntPtr l=new IntPtr(unchecked((int)((uint)((y<<16)|x)))); SendMessage(h,0x0201,new IntPtr(1),l); SendMessage(h,0x0202,new IntPtr(1),l); }
 public static void Key(IntPtr h,uint vk,int scan,bool ext){
   uint down=1u|((uint)scan<<16)|(ext?0x01000000u:0u);
   uint up=0x40000001u|((uint)scan<<16)|(ext?0x01000000u:0u);
   SendMessage(h, vk==0x12?0x0104u:0x0100u, new IntPtr((int)vk), new IntPtr(unchecked((int)down)));
   SendMessage(h, vk==0x12?0x0105u:0x0101u, new IntPtr((int)vk), new IntPtr(unchecked((int)up)));
 }
 public static string Cls(IntPtr h){ StringBuilder s=new StringBuilder(256); GetClassName(h,s,256); return s.ToString(); }
 public static RECT R(IntPtr h){ RECT r; GetWindowRect(h,out r); return r; }
 public static System.Collections.ArrayList Owned(uint pidLhm,IntPtr main,bool drop){
   System.Collections.ArrayList al=new System.Collections.ArrayList();
   EnumProc cb=delegate(IntPtr h,IntPtr lp){
     uint pid; GetWindowThreadProcessId(h,out pid);
     if(pid==pidLhm && h!=main && Cls(h).StartsWith("WindowsForms10.Window.20808")){
       RECT r=R(h); int w=r.R-r.L, hh=r.B-r.T;
       bool ok=drop? (w>100&&hh>200&&r.T>100&&r.L>100) : (r.T>400&&r.T<700&&r.L>800&&hh<200&&w<400&&hh>30);
       if(ok) al.Add(h);
     }
     return true;
   };
   EnumWindows(cb,IntPtr.Zero);
   return al;
 }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
function Probe($tag){
  try{ $r=Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8085/data.json' -TimeoutSec 5; Write-Host "${tag} http=$($r.StatusCode) len=$($r.Content.Length)"; return $true }catch{ Write-Host "${tag} probe: $($_.Exception.Message)"; return $false }
}
# ① config parity + 起 LHM
Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 2
$xml=[xml](Get-Content $cfg -Raw)
($xml.configuration.appSettings.add | Where-Object { $_.key -eq 'runWebServerMenuItem' }).value='False'
$xml.Save($cfg)
Start-Process "$d\LibreHardwareMonitor.exe" -WorkingDirectory $d
Start-Sleep -Seconds 12
Add-Type -AssemblyName UIAutomationClient
$root=[System.Windows.Automation.AutomationElement]::RootElement
$trueC=[System.Windows.Automation.Condition]::TrueCondition
$p=Get-Process LibreHardwareMonitor|Select-Object -First 1; $p.Refresh()
$main=$p.MainWindowHandle
# ② 清场抢前台 + 开 Options
foreach($w in $root.FindAll([System.Windows.Automation.TreeScope]::Children,$trueC)){
  if($w.Current.NativeWindowHandle -ne $main -and $w.Current.NativeWindowHandle -ne 0 -and $w.Current.ClassName -ne 'Progman'){ [LhkWB]::ShowWindow([IntPtr]$w.Current.NativeWindowHandle,6)|Out-Null }
}
Start-Sleep -Milliseconds 300
[LhkWB]::GrabRetry($main)|Out-Null
[LhkWB]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
function OpenAndClick{
  # SendMessage 菜单键序列（不依赖前台；fg 被 SearchHost 锁住时 keybd 无效）
  [LhkWB]::Key($main,0x12,0x38,$false); Start-Sleep -Milliseconds 350
  [LhkWB]::Key($main,0x27,0x4D,$true); Start-Sleep -Milliseconds 200
  [LhkWB]::Key($main,0x27,0x4D,$true); Start-Sleep -Milliseconds 200
  [LhkWB]::Key($main,0x28,0x50,$true); Start-Sleep -Milliseconds 900
  $drops=@([LhkWB]::Owned([uint32]$p.Id,$main,$true))
  if($drops.Count -eq 0){
    # 回退：抢前台 + keybd 链（壳窗占 fg 时 SendMessage 也可能无效）
    [LhkWB]::GrabRetry($main)|Out-Null
    [LhkWB]::Tap(0x12,0x38); Start-Sleep -Milliseconds 400
    [LhkWB]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
    [LhkWB]::Tap(0x27,0x4D); Start-Sleep -Milliseconds 250
    [LhkWB]::Tap(0x0D,0x1C); Start-Sleep -Milliseconds 900
    $drops=@([LhkWB]::Owned([uint32]$p.Id,$main,$true))
  }
  if($drops.Count -eq 0){ Write-Host 'no dropdown'; return $false }
  $drop=$drops[0]
  [LhkWB]::ClickAt($drop,130,366)   # Remote Web Server 行（相对下拉顶）
  Start-Sleep -Milliseconds 900
  $subs=@([LhkWB]::Owned([uint32]$p.Id,$main,$false))
  if($subs.Count -eq 0){ Write-Host 'no submenu'; return $false }
  [LhkWB]::ClickAt($subs[0],70,12)  # Run 行（子菜单首行）
  Start-Sleep -Milliseconds 900
  [LhkWB]::Tap(0x1B,0x01); Start-Sleep -Milliseconds 300
  return $true
}
# ③④ 点击 + probe + 重试
OpenAndClick | Out-Null
if(-not (Probe 'p1')){
  OpenAndClick | Out-Null
  Start-Sleep -Seconds 1
  Probe 'p2' | Out-Null
}
if((Get-Content $cfg -Raw) -match 'runWebServerMenuItem" value="([^"]+)"'){ Write-Host "config runWebServerMenuItem=$($Matches[1])" }
