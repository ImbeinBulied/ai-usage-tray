using System;
using System.Runtime.InteropServices;
public class WidgetWindows {
public delegate bool Callback(IntPtr h, IntPtr p);
[DllImport("user32.dll")] public static extern bool EnumWindows(Callback c, IntPtr p);
[DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint p);
[DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out Rect r);
public struct Rect { public int L,T,R,B; }
public static void Show(uint pid) {
EnumWindows((h,p)=>{uint owner; GetWindowThreadProcessId(h,out owner); if(owner==pid){Rect r; GetWindowRect(h,out r); Console.WriteLine("{0} {1} {2},{3} {4},{5}",h,IsWindowVisible(h),r.L,r.T,r.R,r.B);}return true;},IntPtr.Zero);
}
}
