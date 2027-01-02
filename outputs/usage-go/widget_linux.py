import configparser
import ctypes as C
import json
import math
import os
import sys
import time
import tkinter as tk
import tkinter.font as tkfont
from functools import cache
from pathlib import Path


INK = "#dfe1de"
PAPER = "#141617"
RULE = "#3e4241"


def motion_factor():
    if "KDE" not in os.getenv("XDG_CURRENT_DESKTOP", "").upper().split(":"):
        return 1.0
    config = configparser.ConfigParser(interpolation=None, strict=False)
    directory = Path(os.getenv("XDG_CONFIG_HOME") or Path.home() / ".config")
    try:
        config.read(directory / "kdeglobals", encoding="utf-8")
        return max(0.0, min(2.0, config.getfloat("KDE", "AnimationDurationFactor", fallback=1.0)))
    except (configparser.Error, OSError, ValueError):
        return 1.0


def action(name):
    print(name, flush=True)


def quit_app(source):
    print(f"AI Usage Tray widget: quit requested ({source})", file=sys.stderr, flush=True)
    action("quit")


@cache
def color(value):
    return f"#{value & 255:02x}{value >> 8 & 255:02x}{value >> 16 & 255:02x}"


class XRectangle(C.Structure):
    _fields_ = [("x", C.c_short), ("y", C.c_short),
                ("width", C.c_ushort), ("height", C.c_ushort)]


class X11:
    def __init__(self):
        self.lib = C.CDLL("libX11.so.6")
        self.xext = C.CDLL("libXext.so.6")
        self.xext.XShapeCombineRectangles.argtypes = [
            C.c_void_p, C.c_ulong, C.c_int, C.c_int, C.c_int,
            C.POINTER(XRectangle), C.c_int, C.c_int, C.c_int,
        ]
        self.lib.XOpenDisplay.argtypes = [C.c_char_p]
        self.lib.XOpenDisplay.restype = C.c_void_p
        self.lib.XDefaultRootWindow.argtypes = [C.c_void_p]
        self.lib.XDefaultRootWindow.restype = C.c_ulong
        self.lib.XCloseDisplay.argtypes = [C.c_void_p]
        self.lib.XSync.argtypes = [C.c_void_p, C.c_int]
        self.lib.XFree.argtypes = [C.c_void_p]
        self.lib.XInternAtom.argtypes = [C.c_void_p, C.c_char_p, C.c_int]
        self.lib.XInternAtom.restype = C.c_ulong
        self.lib.XChangeProperty.argtypes = [
            C.c_void_p, C.c_ulong, C.c_ulong, C.c_ulong,
            C.c_int, C.c_int, C.c_void_p, C.c_int,
        ]
        self.lib.XQueryTree.argtypes = [C.c_void_p, C.c_ulong, *[C.c_void_p] * 4]
        self.lib.XQueryPointer.argtypes = [C.c_void_p, C.c_ulong, *[C.c_void_p] * 7]
        self.display = self.lib.XOpenDisplay(None)
        if not self.display:
            raise OSError("X display unavailable")
        self.root = self.lib.XDefaultRootWindow(self.display)

    @cache
    def atom(self, name):
        return self.lib.XInternAtom(self.display, name, 0)

    def frame_window(self, widget):
        widget.update_idletasks()
        # Tk's managed window is the X11 parent of its drawing window.
        root, parent = C.c_ulong(), C.c_ulong()
        children, count = C.c_void_p(), C.c_uint()
        self.lib.XQueryTree(self.display, widget.winfo_id(), C.byref(root), C.byref(parent),
                            C.byref(children), C.byref(count))
        if children:
            self.lib.XFree(children)
        return parent.value

    def prepare(self, widget, circle=None, accepts_focus=True):
        window = self.frame_window(widget)
        if not window or window == self.root:
            return

        def set_property(name, kind, *values):
            data = (C.c_ulong * len(values))(*values)
            self.lib.XChangeProperty(self.display, window, self.atom(name),
                                     self.atom(kind), 32, 0, data, len(values))

        set_property(b"_MOTIF_WM_HINTS", b"_MOTIF_WM_HINTS", 2, 0, 0, 0, 0)
        set_property(b"_NET_WM_DESKTOP", b"CARDINAL", 0xffffffff)
        set_property(b"_NET_WM_STATE", b"ATOM", self.atom(b"_NET_WM_STATE_ABOVE"),
                     self.atom(b"_NET_WM_STATE_SKIP_TASKBAR"), self.atom(b"_NET_WM_STATE_SKIP_PAGER"))
        if not accepts_focus:
            self.ignore_focus(window)
        if circle is not None:
            self.shape(window, *circle)
        self.lib.XSync(self.display, 0)

    def ignore_focus(self, window):
        # Preserve Tk's existing WM_HINTS fields while changing InputHint.
        class WMHints(C.Structure):
            _fields_ = [("flags", C.c_long), ("input", C.c_int),
                        ("initial_state", C.c_int), ("icon_pixmap", C.c_ulong),
                        ("icon_window", C.c_ulong), ("icon_x", C.c_int),
                        ("icon_y", C.c_int), ("icon_mask", C.c_ulong),
                        ("window_group", C.c_ulong)]

        self.lib.XGetWMHints.argtypes = [C.c_void_p, C.c_ulong]
        self.lib.XGetWMHints.restype = C.POINTER(WMHints)
        self.lib.XSetWMHints.argtypes = [C.c_void_p, C.c_ulong, C.POINTER(WMHints)]
        hints = self.lib.XGetWMHints(self.display, window)
        if hints:
            hints.contents.flags |= 1
            hints.contents.input = 0
            self.lib.XSetWMHints(self.display, window, hints)
            self.lib.XFree(hints)

    def shape(self, window, size, badge):
        spans = []
        for cx, cy, radius in [(size / 2, size / 2, size * 11 / 30)] + (
                [(size * 23.5 / 30, size * 5.5 / 30, size * 4.5 / 30)] if badge else []):
            for y in range(size):
                squared = radius**2 - (y + 0.5 - cy)**2
                if squared > 0:
                    half = squared**0.5
                    left, right = round(cx - half), round(cx + half)
                    spans.append((left, y, right - left, 1))
        self.shape_rectangles(window, spans)

    def shape_rectangles(self, window, spans, kind=0):
        rectangles = (XRectangle * len(spans))(*(XRectangle(*span) for span in spans))
        self.xext.XShapeCombineRectangles(self.display, window, kind, 0, 0,
                                          rectangles, len(spans), 0, 0)

    def pointer(self):
        root, child = C.c_ulong(), C.c_ulong()
        x, y, local_x, local_y, mask = (C.c_int() for _ in range(5))
        self.lib.XQueryPointer(self.display, self.root, C.byref(root), C.byref(child),
                               C.byref(x), C.byref(y), C.byref(local_x), C.byref(local_y), C.byref(mask))
        return x.value, y.value, mask.value & 0x700

    def close(self):
        self.lib.XCloseDisplay(self.display)


class Panel:
    def __init__(self, tray, title, width, height, interactive, zoom=1.0):
        self.tray = tray
        self.interactive = interactive
        self.zoom = zoom
        self.width, self.height = self.px(width), self.px(height)
        self.commands = []
        self.rendered = None
        self.animation = None
        self.closing = False
        self.window = tk.Toplevel(tray.root, class_="AI Usage Tray")
        self.window.withdraw()
        self.window.title(title)
        self.window.configure(bg=PAPER)
        self.window.resizable(False, False)
        self.window.attributes("-type", "utility")
        self.window.attributes("-topmost", True)
        self.window.protocol("WM_DELETE_WINDOW", self.hide)
        self.canvas = tk.Canvas(self.window, bg=PAPER, highlightthickness=0)
        self.canvas.pack(fill="both", expand=True)
        if interactive:
            self.tokens = self.button("Tokens", 100, 52, lambda: action("tokens"), False)
            self.tps = self.button("TPS", 156, 44, lambda: action("tps"), False)
            self.health = self.button("Health", 204, 54, lambda: action("health"), False)
            self.refresh = self.button("Refresh", 262, 94, lambda: action("refresh"), True)
            self.month_prev = self.button("<", 286, 24, lambda: action("month-prev"), False, 8, place=False)
            self.month_next = self.button(">", 316, 24, lambda: action("month-next"), False, 8, place=False)
            self.window.bind("<Escape>", lambda _event: self.hide())
            self.window.bind("<F5>", lambda _event: action("refresh"))
            self.window.bind("<Map>", self.on_map)
            self.window.bind("<FocusOut>", lambda _event: tray.root.after_idle(tray.dismiss_unfocused))
        else:
            self.canvas.bind("<Enter>", tray.enter_preview)
            self.canvas.bind("<Leave>", lambda _event: tray.defer_preview_exit())
            self.canvas.bind("<ButtonPress>", lambda _event: self.hide())

    def button(self, text, x, width, command, primary, y=541, place=True):
        button = tk.Button(self.window, text=text, command=command, relief="flat", borderwidth=0,
                           highlightthickness=1, highlightbackground=RULE, highlightcolor="#9ec7f3",
                           bg=INK if primary else PAPER, fg=PAPER if primary else INK,
                           activebackground="#9ec7f3", activeforeground=PAPER,
                           disabledforeground=RULE, font=self.tray.font("", 11, 650), padx=0, pady=0)
        if place:
            px = self.tray.px
            button.place(x=px(x), y=px(y), width=px(width), height=px(20))
        button.slot = (x, y, width)
        return button

    def visible(self):
        return self.window.state() == "normal" and not self.closing

    def contains(self, x, y):
        left, top = self.window.winfo_rootx(), self.window.winfo_rooty()
        return left <= x < left + self.width and top <= y < top + self.height

    def show(self):
        x, y = self.tray.panel_position(self.width, self.height)
        self.window.geometry(f"{self.width}x{self.height}+{x}+{y}")
        self.closing = False
        self.render()
        if self.window.state() != "normal":
            if self.tray.motion:
                self.window.attributes("-alpha", 0.58)
            self.tray.x11.prepare(self.window, accepts_focus=self.interactive)
            self.window.deiconify()
        self.window.lift()
        self.tray.deepseek.position()
        self.fade(1.0, 0.22)
        if self.interactive:
            action("dashboard-open")
            if self.window.winfo_ismapped():
                self.refresh.focus_force()
            self.tray.watch_outside_click()
        else:
            action("preview-open")

    def on_map(self, event):
        if event.widget is self.window and self.visible():
            self.window.after_idle(self.focus_refresh)

    def focus_refresh(self):
        if self.visible():
            self.refresh.focus_force()

    def hide(self, animate=True):
        if self.interactive:
            self.tray.stop_outside_click()
        else:
            self.tray.cancel_preview_exit()
        if self.window.state() == "normal" and animate and self.tray.motion:
            if not self.closing:
                self.closing = True
                self.fade(0.0, 0.14, self.withdraw)
        else:
            self.cancel_fade()
            self.withdraw()

    def withdraw(self):
        was_visible = self.window.state() == "normal"
        self.window.withdraw()
        self.window.attributes("-alpha", 1.0)
        self.closing = False
        if was_visible:
            action("dashboard-close" if self.interactive else "preview-close")
        self.tray.deepseek.position()

    def cancel_fade(self):
        if self.animation is not None:
            self.window.after_cancel(self.animation)
            self.animation = None

    def fade(self, target, seconds, done=None):
        self.cancel_fade()
        initial = float(self.window.attributes("-alpha"))
        duration = seconds * self.tray.motion
        if not duration or initial == target:
            self.window.attributes("-alpha", target)
            if done:
                done()
            return

        started = time.monotonic()

        def frame():
            self.animation = None
            progress = min(1.0, (time.monotonic() - started) / duration)
            eased = 1 - (1 - progress) ** 3 if target > initial else progress ** 2
            self.window.attributes("-alpha", initial + (target - initial) * eased)
            if progress < 1:
                self.animation = self.window.after(16, frame)
            elif done:
                done()

        frame()

    def px(self, value):
        return self.tray.px(value * self.zoom)

    def render(self):
        if self.commands == self.rendered:
            return
        self.rendered = self.commands
        canvas = self.canvas
        canvas.delete("drawing")
        px = self.px
        for cmd in self.commands:
            x, y, w, h = (px(cmd[k]) for k in ("X", "Y", "W", "H"))
            ink = color(cmd["Color"])
            if cmd["Kind"] == "fill":
                canvas.create_rectangle(x, y, x + w, y + h, fill=ink, width=0, tags="drawing")
                continue
            if cmd["Kind"] == "percent":
                num_w = self.tray.font("Cambria", 30 * self.zoom, 400).measure(cmd["Text"])
                pct_font = self.tray.font("Cambria", 13 * self.zoom, 400)
                pct_x = min(x + num_w + px(1), x + px(84) - pct_font.measure("%"))
                y += px(23)
                canvas.create_text(pct_x, y, text="%", font=pct_font,
                                   fill=ink, anchor="w", tags="drawing")
                continue
            font = self.tray.font(cmd["Face"], cmd["Size"] * self.zoom, cmd["Weight"])
            text = cmd["Text"]
            if font.measure(text) > w:
                while text and font.measure(text + "…") > w:
                    text = text[:-1]
                text = text + "…" if text else ""
            align = cmd["Align"]
            anchor = "center" if align == 1 else "e" if align == 2 else "w"
            canvas.create_text(x + (w // 2 if align == 1 else w if align == 2 else 0),
                               y + h // 2, text=text, font=font, fill=ink, anchor=anchor, tags="drawing")


class DeepSeekPill:
    def __init__(self, tray):
        self.tray = tray
        self.alert = None
        self.timer = None
        self.width = 0
        self.window = None

    def show_transition(self, alert):
        if self.alert and self.alert["Boundary"] == alert["Boundary"]:
            return
        if self.window is None:
            self.window = tk.Toplevel(self.tray.root, class_="AI Usage Tray")
            self.window.withdraw()
            self.window.title("DeepSeek Go countdown")
            self.window.attributes("-type", "utility")
            self.window.attributes("-topmost", True)
            self.window.resizable(False, False)
            self.canvas = tk.Canvas(self.window, bg=RULE, highlightthickness=0)
            self.canvas.pack(fill="both", expand=True)
        self.alert = alert
        self.started = time.time()
        self.tick()

    def position(self):
        if self.window is not None and self.alert is not None:
            x, y = self.tray.panel_position(self.width, self.tray.px(30))
            if self.tray.full.visible() or self.tray.compact.visible():
                left, top = self.tray.position
                x = left - self.width - self.tray.px(5)
                if x < 0:
                    x = min(left + self.tray.size + self.tray.px(5), self.tray.screen_width - self.width)
                y = top
            self.window.geometry(f"{self.width}x{self.tray.px(30)}+{x}+{y}")

    def tick(self):
        self.stop_timer()
        if self.alert is None:
            return
        now = time.time()
        until = self.alert["Boundary"] - now
        if until <= -7:
            self.hide()
            return
        upcoming = self.alert["Upcoming"]
        if until <= 0:
            title = "DeepSeek Go " + upcoming
            text = self.alert["Duration"] + " left" if self.alert["Duration"] else ""
        else:
            title = "DeepSeek Go " + upcoming + " in"
            minutes, seconds = divmod(math.ceil(until), 60)
            text = f"{minutes:02d}:{seconds:02d}"
        px = self.tray.px
        font = self.tray.font("", 11, 600)
        title_width = px(21) + font.measure(title) + px(10)
        timer_width = font.measure(text) + px(9)
        expanded_width = max(px(187), title_width + timer_width)
        compact_width = max(px(74), px(21) + timer_width)

        duration = self.tray.motion * .32
        expanded = until <= 0 or now - self.started < 1.6 + duration
        width = expanded_width if expanded else compact_width
        collapsing = duration and until > 0 and 1.6 <= now - self.started < 1.6 + duration
        if collapsing:
            ratio = (now - self.started - 1.6) / duration
            width = round(compact_width + (expanded_width - compact_width) * (1 - ratio) ** 3)
        width = min(width, self.tray.screen_width)
        self.render(width, title if width >= title_width + timer_width else "", text, font)
        if collapsing:
            delay = 16
        elif until > 0:
            delay = max(1, math.ceil((until % 1 or 1) * 1000))
            if now - self.started < 1.6:
                delay = min(delay, max(1, math.ceil((self.started + 1.6 - now) * 1000)))
        else:
            delay = max(1, math.ceil((until + 7) * 1000))
        self.timer = self.window.after(delay, self.tick)

    def render(self, width, title, text, font):
        px = self.tray.px
        height = px(30)
        if self.width == width and self.window.state() == "normal":
            self.canvas.itemconfigure(self.title_item, text=title)
            self.canvas.itemconfigure(self.timer_item, text=text)
            return
        self.width = width
        self.position()
        xid = self.tray.x11.frame_window(self.window)
        if xid and xid != self.tray.x11.root:
            if self.window.state() != "normal":
                self.tray.x11.prepare(self.window, accepts_focus=False)
            radius = height / 2
            spans = []
            for y in range(height):
                inset = round(radius - math.sqrt(max(0, radius**2 - (y + .5 - radius)**2)))
                spans.append((inset, y, width - 2 * inset, 1))
            self.tray.x11.shape_rectangles(xid, spans)
            self.tray.x11.shape_rectangles(xid, [], kind=2)  # Click through the notification.
            self.tray.x11.lib.XSync(self.tray.x11.display, 0)

        accent = "#f37979" if self.alert["Upcoming"] == "Peak" else "#d4d9d6"
        self.canvas.delete("all")
        inset = px(1)
        radius = (height - 2 * inset) / 2
        left, right = inset, width - inset
        self.canvas.create_oval(left, inset, left + 2 * radius, height - inset, fill=PAPER, width=0)
        self.canvas.create_rectangle(left + radius, inset, right - radius, height - inset, fill=PAPER, width=0)
        self.canvas.create_oval(right - 2 * radius, inset, right, height - inset, fill=PAPER, width=0)
        self.canvas.create_oval(px(9), px(12), px(16), px(19), fill=accent, width=0)
        self.title_item = self.canvas.create_text(px(21), height // 2, text=title, fill=INK, font=font, anchor="w")
        self.timer_item = self.canvas.create_text(width - px(9), height // 2, text=text, fill=accent, font=font, anchor="e")
        if self.window.state() != "normal":
            self.window.deiconify()

    def stop_timer(self):
        if self.timer is not None:
            self.window.after_cancel(self.timer)
            self.timer = None

    def hide(self):
        self.stop_timer()
        self.alert = None
        if self.window is not None:
            self.window.withdraw()


class Tray:
    def __init__(self, root, position_file, hover_width, hover_height):
        self.root = root
        self.position_file = position_file
        self.scale = root.winfo_fpixels("1i") / 96
        self.motion = motion_factor()
        self.x11 = X11()
        self.deepseek = DeepSeekPill(self)
        self.size = self.px(30)
        self.frame = {}
        self.position = self.saved_position()
        self.press = None
        self.dragging = False
        self.hover_open = self.hover_exit = self.outside = self.tray_preview = None
        self.buttons = 0
        self.screen_width = root.winfo_screenwidth()
        self.screen_height = root.winfo_screenheight()
        self.canvas = tk.Canvas(root, bg=PAPER, highlightthickness=0, cursor="hand2", takefocus=True)
        self.canvas.pack(fill="both", expand=True)
        self.full = Panel(self, "AI Usage Tray", 370, 564, True)
        # Keep the preview compact on scaled desktops without shrinking below 1:1.
        preview_zoom = min(1.0, max(0.86, 1 / self.scale))
        self.compact = Panel(self, "AI Usage Tray preview", hover_width, hover_height, False, zoom=preview_zoom)
        self.canvas.bind("<Enter>", self.enter_launcher)
        self.canvas.bind("<Leave>", self.leave_launcher)
        self.canvas.bind("<ButtonPress-1>", self.press_launcher)
        self.canvas.bind("<B1-Motion>", self.drag_launcher)
        self.canvas.bind("<ButtonRelease-1>", self.release_launcher)
        self.canvas.bind("<Button-3>", self.context_menu)
        self.canvas.bind("<Return>", lambda _event: self.toggle())
        self.canvas.bind("<space>", lambda _event: self.toggle())
        root.title("AI Usage Tray launcher")
        root.attributes("-type", "utility")
        root.attributes("-topmost", True)
        root.resizable(False, False)
        root.protocol("WM_DELETE_WINDOW", lambda: quit_app("launcher window closed"))
        root.bind("<Escape>", lambda _event: self.full.hide() if self.full.visible() else None)
        root.bind("<F5>", lambda _event: action("refresh") if self.full.visible() else None)
        root.bind("<FocusOut>", lambda _event: root.after_idle(self.dismiss_unfocused))
        self.move(*self.position)
        self.x11.prepare(root, (self.size, False))
        self.render_launcher()
        root.deiconify()

    def close(self):
        self.cancel("hover_open")
        self.full.hide(animate=False)
        self.compact.hide(animate=False)
        self.deepseek.hide()
        self.x11.close()

    def px(self, n):
        return round(n * self.scale)

    @cache
    def font(self, face, size, weight):
        return tkfont.Font(root=self.root, family="Liberation Serif" if face == "Cambria" else "Noto Sans",
                           size=-max(1, self.px(size)), weight="bold" if weight >= 600 else "normal")

    def default_position(self):
        x1, y1 = self.root.winfo_screenwidth(), self.root.winfo_screenheight()
        return x1 - self.px(46), y1 - self.px(46)

    def saved_position(self):
        try:
            x, y = json.loads(self.position_file.read_text())
            return self.px(x), self.px(y)
        except (OSError, ValueError, TypeError):
            return self.default_position()

    def move(self, x, y):
        x = max(0, min(x, self.screen_width - self.size))
        y = max(0, min(y, self.screen_height - self.size))
        self.position = x, y
        self.root.geometry(f"{self.size}x{self.size}+{x}+{y}")
        self.deepseek.position()

    def panel_position(self, width, height):
        x, y = self.position
        left = max(0, min(x + self.size - width, self.screen_width - width))
        top = y - height - self.px(5)
        if top < 0:
            top = min(y + self.size + self.px(5), self.screen_height - height)
        return left, max(0, top)

    def cancel(self, name):
        pending = getattr(self, name)
        if pending:
            self.root.after_cancel(pending)
            setattr(self, name, None)

    def cancel_preview_exit(self):
        self.cancel("hover_exit")
        self.cancel("tray_preview")

    def defer_preview_exit(self):
        self.cancel("hover_exit")
        self.hover_exit = self.root.after(150, self.compact.hide)

    def enter_preview(self, _event):
        self.cancel_preview_exit()
        if self.compact.closing:
            self.show_preview()

    def enter_launcher(self, event):
        self.enter_preview(event)
        if not self.compact.visible() and not self.full.visible():
            self.hover_open = self.root.after(220, self.show_preview)

    def leave_launcher(self, _event):
        self.cancel("hover_open")
        if self.compact.visible():
            self.defer_preview_exit()

    def show_preview(self):
        self.hover_open = None
        if not self.full.visible() and self.press is None:
            self.compact.show()

    def show_full(self):
        self.compact.hide(animate=False)
        self.full.show()

    def toggle(self):
        if self.full.visible():
            self.full.hide()
        else:
            self.show_full()

    def press_launcher(self, event):
        self.cancel("hover_open")
        self.compact.hide(animate=False)
        self.press = event.x_root, event.y_root, *self.position
        self.dragging = False

    def drag_launcher(self, event):
        if self.press is None:
            return
        x, y, left, top = self.press
        dx, dy = event.x_root - x, event.y_root - y
        if self.dragging or abs(dx) + abs(dy) >= self.px(5):
            self.dragging = True
            self.full.hide(animate=False)
            self.move(left + dx, top + dy)

    def release_launcher(self, event):
        if self.press is None:
            return
        self.press = None
        if self.dragging:
            self.dragging = False
            try:
                coords = [round(value / self.scale) for value in self.position]
                self.position_file.write_text(json.dumps(coords))
            except OSError:
                pass
        elif 0 <= event.x < self.size and 0 <= event.y < self.size:
            self.toggle()

    def context_menu(self, event):
        self.cancel("hover_open")
        self.full.hide(animate=False)
        self.compact.hide(animate=False)
        self.hide_context_menu()

        items = [
            ("Open dashboard", lambda: action("show-usage")),
            ("Monthly tokens", lambda: action("show-tokens")),
            ("Model speed (TPS)", lambda: action("show-tps")),
            ("Provider health", lambda: action("show-health")),
            ("Refresh usage", lambda: action("refresh")),
            ("Reset position", self.reset_position),
            ("Quit", lambda: quit_app("launcher context menu")),
        ]
        win = tk.Toplevel(self.root)
        win.withdraw()
        win.title("AI Usage Tray menu")
        win.attributes("-type", "utility")
        win.attributes("-topmost", True)
        win.resizable(False, False)
        win.configure(bg=RULE, padx=1, pady=1)

        body = tk.Frame(win, bg=PAPER, padx=4, pady=4)
        body.pack(fill="both", expand=True)

        def choose(callback):
            self.hide_context_menu()
            callback()

        for label, callback in items:
            btn = tk.Button(
                body,
                text=label,
                anchor="w",
                relief="flat",
                bd=0,
                padx=10,
                pady=4,
                bg=PAPER,
                fg=INK,
                activebackground="#323634",
                activeforeground=INK,
                highlightthickness=0,
                cursor="hand2",
                command=lambda cb=callback: choose(cb),
            )
            btn.pack(fill="x")

        win.update_idletasks()
        w = max(150, win.winfo_reqwidth())
        h = win.winfo_reqheight()
        x = min(max(8, event.x_root - w + 12), self.screen_width - w - 8)
        y = event.y_root - h - 8
        if y < 8:
            y = min(event.y_root + 8, self.screen_height - h - 8)
        win.geometry(f"{w}x{h}+{x}+{y}")
        win.deiconify()
        self.x11.prepare(win)
        win.lift()
        win.focus_force()
        win.bind("<Escape>", lambda _e: self.hide_context_menu())
        win.bind("<FocusOut>", lambda _e: self.root.after_idle(self.dismiss_context_menu))
        self._context_menu = win

    def hide_context_menu(self):
        old = getattr(self, "_context_menu", None)
        self._context_menu = None
        if old is not None:
            try:
                old.destroy()
            except tk.TclError:
                pass

    def dismiss_context_menu(self):
        menu = getattr(self, "_context_menu", None)
        if menu is None:
            return
        focused = self.root.focus_displayof()
        if focused is None or focused.winfo_toplevel() is not menu:
            self.hide_context_menu()

    def reset_position(self):
        try:
            self.position_file.unlink(missing_ok=True)
        except OSError:
            pass
        self.move(*self.default_position())

    def dismiss_unfocused(self):
        focused = self.root.focus_displayof()
        if self.full.visible() and (focused is None or focused.winfo_toplevel() not in (self.root, self.full.window)):
            self.full.hide(animate=False)

    def watch_outside_click(self):
        if self.outside is None:
            self.buttons = self.x11.pointer()[2]
            self.outside = self.root.after(200, self.check_outside_click)

    def stop_outside_click(self):
        self.cancel("outside")

    def check_outside_click(self):
        self.outside = None
        x, y, buttons = self.x11.pointer()
        left, top = self.position
        on_launcher = left <= x < left + self.size and top <= y < top + self.size
        if buttons & ~self.buttons and not on_launcher and not self.full.contains(x, y):
            self.full.hide(animate=False)
            return
        self.buttons = buttons
        if self.full.visible():
            self.outside = self.root.after(200, self.check_outside_click)

    def render_launcher(self):
        px = self.px
        accent = "#dc4a4c" if self.frame.get("Period") == "Peak" else "#8f9d95"
        self.canvas.delete("launcher")
        self.canvas.create_oval(px(4), px(4), px(26), px(26), fill=accent, width=0, tags="launcher")
        self.canvas.create_oval(px(5.5), px(5.5), px(24.5), px(24.5), fill="#363b38", width=0, tags="launcher")
        extent = self.frame.get("Remaining", 0) * 3.6
        if extent >= 360:
            self.canvas.create_oval(px(5.5), px(5.5), px(24.5), px(24.5), fill=accent, width=0, tags="launcher")
        elif extent > 0:
            self.canvas.create_arc(px(5.5), px(5.5), px(24.5), px(24.5),
                                   start=90, extent=-extent, fill=accent, width=0, tags="launcher")
        if self.frame.get("Warning"):
            self.canvas.create_oval(px(19), px(1), px(28), px(10), fill="#0f1110", width=0, tags="launcher")
            badge = "#f37979" if self.frame["Warning"] == "Peak" else "#d4d9d6"
            self.canvas.create_oval(px(20), px(2), px(27), px(9), fill=badge, width=0, tags="launcher")

    def update_frame(self, frame):
        if "Remaining" in frame or "Full" in frame:
            if frame.get("DeepSeek"):
                self.deepseek.show_transition(frame["DeepSeek"])
            redraw = any(frame.get(key) != self.frame.get(key) for key in ("Remaining", "Period", "Warning"))
            reshape = bool(frame.get("Warning")) != bool(self.frame.get("Warning"))
            self.frame = frame
            if "Full" in frame:
                self.full.commands = frame["Full"]
            if "Compact" in frame:
                self.compact.commands = frame["Compact"]
            if "TokensView" in frame or "Full" in frame:
                self.full.tokens.configure(text="Usage" if frame.get("TokensView") else "Tokens")
                self.full.tps.configure(text="Usage" if frame.get("TPSView") else "TPS")
                self.full.health.configure(text="Usage" if frame.get("HealthView") else "Health")
                self.full.refresh.configure(state="disabled" if frame.get("Refreshing") else "normal",
                                            text="Refreshing…" if frame.get("Refreshing") else "Refresh")
                if frame.get("TokensView"):
                    for button in (self.full.month_prev, self.full.month_next):
                        x, y, w = button.slot
                        button.place(x=self.px(x), y=self.px(y),
                                     width=self.px(w), height=self.px(22))
                    self.full.month_prev.configure(state="normal")
                    self.full.month_next.configure(state="disabled" if frame.get("MonthOffset", 0) >= 0 else "normal")
                else:
                    self.full.month_prev.place_forget()
                    self.full.month_next.place_forget()
            for panel in (self.full, self.compact):
                if panel.visible():
                    panel.render()
            if redraw:
                self.render_launcher()
            if reshape:
                window = self.x11.frame_window(self.root)
                if window and window != self.x11.root:
                    self.x11.shape(window, self.size, bool(frame.get("Warning")))
                    self.x11.lib.XSync(self.x11.display, 0)
        if frame.get("View") == "full":
            self.show_full()
        elif frame.get("View") == "compact":
            self.cancel_preview_exit()
            self.full.hide(animate=False)
            self.compact.show()
            self.tray_preview = self.root.after(5000, self.compact.hide)


def handle_frame_line(tray, line):
    if not line.strip():
        return
    try:
        frame = json.loads(line)
        if not isinstance(frame, dict):
            raise ValueError(f"expected JSON object, got {type(frame).__name__}")
        tray.update_frame(frame)
    except Exception as exc:
        print(f"AI Usage Tray widget: ignoring malformed frame: {exc}", file=sys.stderr, flush=True)


def main():
    root = tk.Tk(className="AI Usage Tray")
    root.withdraw()
    tray = Tray(root, Path(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3]))
    pending = bytearray()

    def read(_fd, _mask):
        chunk = os.read(0, 65536)
        if not chunk:
            root.quit()
            return
        pending.extend(chunk)
        while (end := pending.find(b"\n")) >= 0:
            line = bytes(pending[:end])
            del pending[:end + 1]
            handle_frame_line(tray, line)

    root.createfilehandler(0, tk.READABLE, read)
    try:
        root.mainloop()
    finally:
        tray.close()
        root.destroy()


if __name__ == "__main__":
    main()
