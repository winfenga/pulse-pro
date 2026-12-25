# m10-front.ps1: foreground our shell window (class PulseProShell) so screenshots see it.
$src = @'
using System;
using System.Runtime.InteropServices;
using System.Text;
public class M10Front {
    public delegate bool EnumProc(IntPtr h, IntPtr lp);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb, IntPtr lp);
    [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetClassNameW(IntPtr h, StringBuilder b, int max);
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
    [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int cmd);
    public static IntPtr Find(string cls) {
        IntPtr f = IntPtr.Zero;
        EnumProc cb = delegate(IntPtr h, IntPtr lp) {
            StringBuilder sb = new StringBuilder(256);
            GetClassNameW(h, sb, 256);
            if (sb.ToString() == cls) { f = h; return false; }
            return true;
        };
        EnumWindows(cb, IntPtr.Zero);
        return f;
    }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
$h = [M10Front]::Find("PulseProShell")
Write-Output ("hwnd=" + $h)
if ($h -ne [IntPtr]::Zero) {
    [void][M10Front]::ShowWindow($h, 9)
    [void][M10Front]::SetForegroundWindow($h)
}