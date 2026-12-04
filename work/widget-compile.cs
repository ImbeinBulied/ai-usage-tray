using System;
using System.Collections;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Windows.Forms;
using System.Management.Automation.Runspaces;

public static class UsageTrayEvents
{
    // Keep native message dispatch independent of whichever runspace was last active.
    private static void Invoke(Runspace ui, Action action)
    {
        var previous = Runspace.DefaultRunspace;
        Runspace.DefaultRunspace = ui;
        try { action(); }
        finally { Runspace.DefaultRunspace = previous; }
    }

    public static EventHandler Bind(EventHandler handler)
    {
        var ui = Runspace.DefaultRunspace;
        return (sender, e) => Invoke(ui, () => handler(sender, e));
    }

    public static KeyEventHandler BindKey(KeyEventHandler handler)
    {
        var ui = Runspace.DefaultRunspace;
        return (sender, e) => Invoke(ui, () => handler(sender, e));
    }

    public static FormClosingEventHandler BindClosing(FormClosingEventHandler handler)
    {
        var ui = Runspace.DefaultRunspace;
        return (sender, e) => Invoke(ui, () => handler(sender, e));
    }
}

public sealed class UsageDragButton : Button
{
    private Point origin, start;
    private bool dragged;

    protected override void OnMouseDown(MouseEventArgs e)
    {
        if (e.Button == MouseButtons.Left)
        {
            dragged = false;
            origin = Cursor.Position;
            start = FindForm().Location;
        }
        base.OnMouseDown(e);
    }

    protected override void OnMouseMove(MouseEventArgs e)
    {
        base.OnMouseMove(e);
        if (!Capture || e.Button != MouseButtons.Left) return;
        Point cursor = Cursor.Position;
        int dx = cursor.X - origin.X, dy = cursor.Y - origin.Y;
        Size threshold = SystemInformation.DragSize;
        if (!dragged && Math.Abs(dx) * 2 < threshold.Width && Math.Abs(dy) * 2 < threshold.Height) return;
        dragged = true;
        Form window = FindForm();
        Rectangle area = Screen.FromPoint(cursor).WorkingArea;
        window.Location = new Point(
            Math.Max(area.Left, Math.Min(start.X + dx, area.Right - window.Width)),
            Math.Max(area.Top, Math.Min(start.Y + dy, area.Bottom - window.Height)));
    }

    protected override void OnClick(EventArgs e)
    {
        if (!dragged) base.OnClick(e);
    }

    protected override void OnMouseUp(MouseEventArgs e)
    {
        base.OnMouseUp(e);
        if (e.Button == MouseButtons.Left) dragged = false;
    }
}

public static class UsageTrayPainting
{
    public static void AttachCard(Panel panel, Color canvas, Brush border, Brush surface)
    {
        panel.Paint += (sender, e) =>
        {
            e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
            e.Graphics.Clear(canvas);
            FillRounded(e.Graphics, border, 0, 0, panel.Width, panel.Height, 12);
            FillRounded(e.Graphics, surface, 1, 1, panel.Width - 2, panel.Height - 2, 11);
        };
    }

    public static void AttachBar(Label bar, Brush track)
    {
        bar.Paint += (sender, e) =>
        {
            var data = (IDictionary)bar.Tag;
            var filled = (int)Math.Round(bar.Width * Convert.ToDouble(data["Fraction"]));
            e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
            FillRounded(e.Graphics, track, 0, 0, bar.Width, bar.Height, 3);
            FillRounded(e.Graphics, (Brush)data["Accent"], 0, 0, filled, bar.Height, 3);
        };
    }

    private static void FillRounded(Graphics graphics, Brush brush, int x, int y, int width, int height, int radius)
    {
        if (width <= 0 || height <= 0) return;
        int diameter = Math.Min(2 * radius, Math.Min(width, height));
        using (var path = new GraphicsPath())
        {
            path.AddArc(x, y, diameter, diameter, 180, 90);
            path.AddArc(x + width - diameter, y, diameter, diameter, 270, 90);
            path.AddArc(x + width - diameter, y + height - diameter, diameter, diameter, 0, 90);
            path.AddArc(x, y + height - diameter, diameter, diameter, 90, 90);
            path.CloseFigure();
            graphics.FillPath(brush, path);
        }
    }
}
