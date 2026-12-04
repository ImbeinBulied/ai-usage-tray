Add-Type -AssemblyName System.Windows.Forms,System.Drawing
Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class TrayInspect {
[DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c,string n);
[DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
[DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h,uint m,UIntPtr w,IntPtr l);
[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h,out R r);
[DllImport("user32.dll")] public static extern void mouse_event(uint f,uint x,uint y,uint data,UIntPtr e);
public struct R {public int L,T,Rt,B;}
}
'@
function Capture($handle,$name) {
 $r=New-Object TrayInspect+R
 if (![TrayInspect]::GetWindowRect($handle,[ref]$r)) { throw 'Unable to get window bounds' }
 $b=[Drawing.Bitmap]::new(($r.Rt-$r.L),($r.B-$r.T))
 $g=[Drawing.Graphics]::FromImage($b)
 try { $g.CopyFromScreen($r.L,$r.T,0,0,$b.Size); $b.Save((Join-Path (Resolve-Path work).Path $name)) } finally { $g.Dispose(); $b.Dispose() }
}
function Click {
 [TrayInspect]::mouse_event(2,0,0,0,[UIntPtr]::Zero)
 Start-Sleep -Milliseconds 65
 [TrayInspect]::mouse_event(4,0,0,0,[UIntPtr]::Zero)
 Start-Sleep -Milliseconds 240
}
$button=[TrayInspect]::FindWindow('CodexUsageTrayGoWindow','AI Usage Button')
$dash=[TrayInspect]::FindWindow('CodexUsageTrayGoDashboard','AI Usage Dashboard')
$hover=[TrayInspect]::FindWindow('CodexUsageTrayGoHover','AI Usage Preview')
if ($button -eq [IntPtr]::Zero -or $dash -eq [IntPtr]::Zero -or $hover -eq [IntPtr]::Zero) { throw "Missing handles: $button $dash $hover" }
$r=New-Object TrayInspect+R
[void][TrayInspect]::GetWindowRect($button,[ref]$r)
$at=[Drawing.Point]::new(($r.L+15),($r.T+15))
$old=[Windows.Forms.Cursor]::Position
try {
 [Windows.Forms.Cursor]::Position=[Drawing.Point]::new(($at.X-100),$at.Y)
 Start-Sleep -Milliseconds 150
 [Windows.Forms.Cursor]::Position=$at
 Start-Sleep -Milliseconds 80
 if (![TrayInspect]::IsWindowVisible($hover)) { throw 'Hover did not appear' }
 Capture $hover 'go-live-hover.png'
 Click
 if (![TrayInspect]::IsWindowVisible($dash)) { throw 'Dashboard did not open' }
 Capture $dash 'go-live-ledger.png'
 $dr=New-Object TrayInspect+R
 [void][TrayInspect]::GetWindowRect($dash,[ref]$dr)
 [void][TrayInspect]::SendMessage($dash,0x202,[UIntPtr]::Zero,[IntPtr]((435 -shl 16) -bor 80))
 Start-Sleep -Milliseconds 160
 $after=New-Object TrayInspect+R
 [void][TrayInspect]::GetWindowRect($dash,[ref]$after)
 if ($dr.L -ne $after.L -or $dr.T -ne $after.T -or $dr.B -ne $after.B) { throw 'Expanded panel moved the window' }
 Capture $dash 'go-live-expanded.png'
 if ((Get-FileHash work/go-live-expanded.png).Hash -eq (Get-FileHash work/go-live-ledger.png).Hash) { throw 'Antigravity panel did not change' }
 [void][TrayInspect]::SendMessage($dash,0x202,[UIntPtr]::Zero,[IntPtr]((435 -shl 16) -bor 80))
 [Windows.Forms.Cursor]::Position=$at
 Click
 if ([TrayInspect]::IsWindowVisible($dash)) { throw 'Icon did not close dashboard' }
 'Hover, open, in-place expansion, and icon close passed.'
} finally { [Windows.Forms.Cursor]::Position=$old }



