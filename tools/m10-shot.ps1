# m10-shot.ps1 - find "Pulse Pro Shell" windows (WSLg or native) and screenshot them.
# Pit 27: DPI-unaware; pit 28: ASCII-only; C#-side enumeration (lhm-menu28 pattern).
param(
    [string]$OutPrefix = "shot-m10-linux",
    [string]$DocsDir = "C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro\docs"
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
$src = @'
using System;
using System.Runtime.InteropServices;
using System.Text;
using System.Collections.Generic;
public class M10Shot {
    public delegate bool EnumProc(IntPtr h, IntPtr lp);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb, IntPtr lp);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowTextW(IntPtr h, StringBuilder buf, int max);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr hdc, uint flags);
    public struct RECT { public int L, T, R, B; }
    public static List<string> Titles = new List<string>();
    public static void ListAll() {
        Titles.Clear();
        EnumProc cb = delegate(IntPtr h, IntPtr lp) {
            if (!IsWindowVisible(h)) return true;
            StringBuilder sb = new StringBuilder(512);
            GetWindowTextW(h, sb, 512);
            string t = sb.ToString();
            if (t.Length > 0) Titles.Add(t + "\x1F" + h.ToString());
            return true;
        };
        EnumWindows(cb, IntPtr.Zero);
    }
    public static RECT RectOf(IntPtr h) { RECT r; GetWindowRect(h, out r); return r; }
}
'@
Add-Type -TypeDefinition $src -Language CSharp
[M10Shot]::ListAll()
$hits = [M10Shot]::Titles | Where-Object { ($_ -split "\x1F")[0].StartsWith("Pulse Pro Shell") }
if (-not $hits) { Write-Output "NO_WINDOW_FOUND"; exit 1 }
$n = 0
foreach ($line in $hits) {
    $n++
    $parts = $line -split "\x1F"
    $title = $parts[0]
    $h = [IntPtr]::new([int64]$parts[1])
    $r = [M10Shot]::RectOf($h)
    $wd = $r.R - $r.L; $ht = $r.B - $r.T
    if ($wd -le 0 -or $ht -le 0) { Write-Output ("SKIP zero-size: " + $title); continue }
    $bmp = New-Object System.Drawing.Bitmap $wd, $ht
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    # PrintWindow(PW_RENDERFULLCONTENT) captures occluded windows (Edge overlay); fallback CopyFromScreen.
    $hdc = $g.GetHdc()
    $ok = [M10Shot]::PrintWindow($h, $hdc, 2)
    $g.ReleaseHdc($hdc)
    if (-not $ok) { $g.CopyFromScreen($r.L, $r.T, 0, 0, [System.Drawing.Size]::new($wd, $ht)) }
    $g.Dispose()
    $safe = ($title -replace '[^\w]+', '-')
    $out = Join-Path $DocsDir ("{0}-{1}.png" -f $OutPrefix, $safe)
    $bmp.Save($out, [System.Drawing.Imaging.ImageFormat]::Png)
    $bmp.Dispose()
    Write-Output ("SHOT " + $out + " " + $wd + "x" + $ht + " title=" + $title)
}
