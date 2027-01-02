import io
import tempfile
import time
import tkinter as tk
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import call, patch

import widget_linux as widget


class HoverTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        root = tk.Tk(className="AI Usage Tray test")
        root.withdraw()
        self.addCleanup(root.destroy)
        self.tray = widget.Tray(root, Path(directory.name) / "launcher.json", 384, 376)
        self.addCleanup(self.tray.close)
        self.tray.motion = 1.0
        self.tray.show_preview()
        self.pump()
        self.assertTrue(self.tray.compact.visible())

    def pump(self, seconds=0.05):
        until = time.monotonic() + seconds
        while time.monotonic() < until:
            self.tray.root.update()
            time.sleep(0.005)

    def test_leave_closes_without_polling_global_cursor(self):
        self.tray.canvas.event_generate("<Leave>")
        self.pump(0.25)
        self.assertFalse(self.tray.compact.visible())
        self.pump(0.15)
        self.assertEqual(self.tray.compact.window.state(), "withdrawn")

    def test_preview_and_dashboard_emit_visibility_actions(self):
        self.tray.compact.hide(animate=False)
        self.pump()
        with patch.object(widget, "action") as mock_action:
            self.tray.show_preview()
            self.pump()
            self.tray.show_full()
            self.pump()
            self.assertEqual(mock_action.call_args_list, [
                call("preview-open"),
                call("preview-close"),
                call("dashboard-open"),
            ])

    def test_popup_enter_cancels_dismissal_until_pointer_leaves(self):
        self.tray.canvas.event_generate("<Leave>")
        self.tray.compact.canvas.event_generate("<Enter>")
        self.pump(0.25)
        self.assertTrue(self.tray.compact.visible())
        self.tray.compact.canvas.event_generate("<Leave>")
        self.pump(0.25)
        self.assertFalse(self.tray.compact.visible())

    def test_reselecting_preview_replaces_dismissal_timer(self):
        root = self.tray.root
        self.tray.motion = 0
        after = root.after

        def short_timeout(delay, callback, *args):
            return after(160 if delay == 5000 else delay, callback, *args)

        with patch.object(root, "after", side_effect=short_timeout):
            self.tray.update_frame({"View": "compact"})
            self.pump(0.09)
            self.tray.update_frame({"View": "compact"})
            self.pump(0.095)
            self.assertTrue(self.tray.compact.visible())
            self.pump(0.09)
            self.assertFalse(self.tray.compact.visible())

    def test_reopening_interrupts_fade_out(self):
        panel = self.tray.compact
        panel.hide()
        self.pump(0.04)
        self.assertEqual(panel.window.state(), "normal")
        self.assertTrue(panel.closing)
        panel.canvas.event_generate("<Enter>")
        self.pump(0.26)
        self.assertTrue(panel.visible())
        self.assertIsNone(panel.animation)
        self.assertAlmostEqual(float(panel.window.attributes("-alpha")), 1.0)

    def test_deepseek_pill_counts_down_and_announces_both_transitions(self):
        pill = self.tray.deepseek
        transition = 1_800_000_000
        for upcoming in ("Peak", "Off-peak"):
            with self.subTest(upcoming=upcoming), patch.object(widget.time, "time") as now:
                def displayed():
                    return [pill.canvas.itemcget(item, "text") for item in pill.canvas.find_all()
                            if pill.canvas.type(item) == "text" and pill.canvas.itemcget(item, "text")]

                now.return_value = transition - 9
                pill.show_transition({"Boundary": transition, "Upcoming": upcoming, "Duration": "3h 0m"})
                self.assertEqual(displayed(), [f"DeepSeek Go {upcoming} in", "00:09"])
                now.return_value = transition - 1
                pill.tick()
                self.assertEqual(displayed(), ["00:01"])
                now.return_value = transition
                pill.tick()
                self.assertEqual(displayed(), [f"DeepSeek Go {upcoming}", "3h 0m left"])
                now.return_value = transition + 7
                pill.tick()
                self.assertEqual(pill.window.state(), "withdrawn")
                self.assertIsNone(pill.timer)

    def test_deepseek_pill_leaves_space_for_weekend_confirmation(self):
        pill = self.tray.deepseek
        transition = 1_800_000_000
        with patch.object(widget.time, "time") as now:
            now.return_value = transition - 1
            pill.show_transition({"Boundary": transition, "Upcoming": "Off-peak", "Duration": "63h 0m"})
            now.return_value = transition
            pill.tick()
        text_items = [i for i in pill.canvas.find_all() if pill.canvas.type(i) == "text"]
        self.assertEqual([pill.canvas.itemcget(i, "text") for i in text_items],
                         ["DeepSeek Go Off-peak", "63h 0m left"])
        title_right = pill.canvas.bbox(text_items[0])[2]
        duration_left = pill.canvas.bbox(text_items[1])[0]
        self.assertGreaterEqual(duration_left - title_right, self.tray.px(6))

    def test_disabled_motion_hides_immediately(self):
        self.tray.motion = 0
        panel = self.tray.compact
        panel.hide()
        self.assertEqual(panel.window.state(), "withdrawn")
        self.assertIsNone(panel.animation)

    def test_root_focus_out_dismisses_open_dashboard(self):
        self.tray.motion = 0
        self.tray.show_full()
        self.pump()
        self.assertTrue(self.tray.full.visible())
        with patch.object(self.tray.root, "focus_displayof", return_value=None):
            self.tray.root.event_generate("<FocusOut>")
            self.pump()
        self.assertFalse(self.tray.full.visible())

    def test_dashboard_focus_out_and_escape_dismiss_and_f5_refreshes_while_disabled(self):
        self.tray.motion = 0
        self.tray.show_full()
        self.pump()
        self.tray.full.refresh.configure(state="disabled")
        with patch.object(widget, "action") as mock_action:
            self.tray.full.window.event_generate("<F5>")
            self.pump()
            mock_action.assert_called_once_with("refresh")
        self.tray.full.window.event_generate("<Escape>")
        self.pump()
        self.assertFalse(self.tray.full.visible())
        self.tray.show_full()
        self.pump()
        with patch.object(self.tray.root, "focus_displayof", return_value=None):
            self.tray.full.window.event_generate("<FocusOut>")
            self.pump()
        self.assertFalse(self.tray.full.visible())

    def test_health_button_emits_action_and_tracks_active_view(self):
        self.tray.motion = 0
        self.tray.show_full()
        self.pump()
        with patch.object(widget, "action") as mock_action:
            self.tray.full.health.invoke()
            mock_action.assert_called_once_with("health")
        self.tray.update_frame({
            "Full": [],
            "Compact": [],
            "Remaining": 50,
            "Period": "Off-peak",
            "Warning": "",
            "Refreshing": False,
            "HealthView": True,
        })
        self.assertEqual(self.tray.full.health.cget("text"), "Usage")
        self.tray.update_frame({
            "Full": [],
            "Compact": [],
            "Remaining": 50,
            "Period": "Off-peak",
            "Warning": "",
            "Refreshing": False,
            "HealthView": False,
        })
        self.assertEqual(self.tray.full.health.cget("text"), "Health")

    def test_month_buttons_emit_actions_and_track_offset(self):
        self.tray.motion = 0
        self.tray.show_full()
        self.pump()
        frame = {
            "Full": [], "Compact": [], "Remaining": 50,
            "Period": "Off-peak", "Warning": "", "Refreshing": False,
            "TokensView": True, "MonthOffset": -1,
        }
        self.tray.update_frame(frame)
        with patch.object(widget, "action") as mock_action:
            self.tray.full.month_prev.invoke()
            self.tray.full.month_next.invoke()
            self.assertEqual([c.args[0] for c in mock_action.call_args_list],
                             ["month-prev", "month-next"])
        self.assertEqual(self.tray.full.month_next.cget("state"), "normal")
        frame["MonthOffset"] = 0
        self.tray.update_frame(frame)
        self.assertEqual(self.tray.full.month_next.cget("state"), "disabled")
        frame["TokensView"] = False
        self.tray.update_frame(frame)
        self.assertEqual(self.tray.full.month_prev.winfo_manager(), "")

    def test_tokens_button_emits_action_and_tracks_active_view(self):
        self.tray.motion = 0
        self.tray.show_full()
        self.pump()
        with patch.object(widget, "action") as mock_action:
            self.tray.full.tokens.invoke()
            mock_action.assert_called_once_with("tokens")
        self.tray.update_frame({
            "Full": [],
            "Compact": [],
            "Remaining": 50,
            "Period": "Off-peak",
            "Warning": "",
            "Refreshing": False,
            "TokensView": True,
        })
        self.assertEqual(self.tray.full.tokens.cget("text"), "Usage")
        self.tray.update_frame({
            "Full": [],
            "Compact": [],
            "Remaining": 50,
            "Period": "Off-peak",
            "Warning": "",
            "Refreshing": False,
            "TokensView": False,
        })
        self.assertEqual(self.tray.full.tokens.cget("text"), "Tokens")
        labels = [child.cget("text") for child in self.tray.full.window.winfo_children()
                  if isinstance(child, tk.Button)]
        self.assertNotIn("Hide", labels)

    def test_month_buttons_not_placed_before_first_frame(self):
        self.assertEqual(self.tray.full.month_prev.winfo_manager(), "")
        self.assertEqual(self.tray.full.month_next.winfo_manager(), "")

    def test_outside_click_poll_uses_200ms_interval(self):
        self.tray.motion = 0
        self.tray.stop_outside_click()
        with patch.object(self.tray.root, "after", return_value="after-id") as mock_after:
            self.tray.watch_outside_click()
            mock_after.assert_called_once_with(200, self.tray.check_outside_click)
        self.tray.outside = None

    def test_x11_caches_libxext(self):
        self.assertIsNotNone(self.tray.x11.xext)
        with patch.object(widget.C, "CDLL") as mock_cdll:
            window = self.tray.x11.frame_window(self.tray.root)
            if window and window != self.tray.x11.root:
                self.tray.x11.shape_rectangles(window, [(0, 0, 10, 10)])
            mock_cdll.assert_not_called()

    def test_malformed_frame_line_logged_without_crashing(self):
        buf = io.StringIO()
        with patch.object(widget.sys, "stderr", buf):
            widget.handle_frame_line(self.tray, b"{not valid json")
            widget.handle_frame_line(self.tray, b"[1, 2, 3]")
            widget.handle_frame_line(self.tray, b'{"Remaining": "bad-type"}')
        self.assertIn("ignoring malformed frame", buf.getvalue())

    def test_launcher_only_frame_updates_launcher_without_panel_commands(self):
        sentinel = [{"Kind": "fill", "X": 0, "Y": 0, "W": 10, "H": 10, "Color": 0}]
        self.tray.full.commands = sentinel
        self.tray.update_frame({
            "Remaining": 75,
            "Period": "Peak",
            "Warning": "",
            "Refreshing": False,
        })
        self.assertEqual(self.tray.frame["Remaining"], 75)
        self.assertEqual(self.tray.full.commands, sentinel)

    def test_context_menu_includes_tps_and_routes_actions(self):
        event = SimpleNamespace(x_root=100, y_root=100)
        self.tray.context_menu(event)
        menu = self.tray._context_menu
        self.assertIsNotNone(menu)
        buttons = {}
        for frame in menu.winfo_children():
            for child in frame.winfo_children():
                if isinstance(child, tk.Button):
                    buttons[child.cget("text")] = child
        for label in ("Open dashboard", "Monthly tokens", "Model speed (TPS)", "Provider health"):
            self.assertIn(label, buttons)
        with patch.object(widget, "action") as mock_action:
            buttons["Model speed (TPS)"].invoke()
            self.tray.context_menu(event)
            open_btn = next(
                child
                for frame in self.tray._context_menu.winfo_children()
                for child in frame.winfo_children()
                if isinstance(child, tk.Button) and child.cget("text") == "Open dashboard"
            )
            open_btn.invoke()
            self.assertEqual(mock_action.call_args_list, [
                call("show-tps"),
                call("show-usage"),
            ])
        self.tray.hide_context_menu()


if __name__ == "__main__":
    unittest.main()
