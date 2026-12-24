#!/usr/bin/env python3
"""观澜 Windows 同花顺半自动执行 Agent.

连接服务端 /api/execution/ws，接收主动推送的执行单；按全局热键激活同花顺
远航版，通过快捷键 + 剪贴板填写代码/价格/数量，停在最终提交前，由人工点击
买入/卖出确认。Agent 不保存券商账号密码，不自动提交委托。
"""

from __future__ import annotations

import argparse
import asyncio
import getpass
import inspect
import json
import os
import sys
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

try:
    import pyperclip
except ImportError:  # pragma: no cover - checked at runtime with a clear message
    pyperclip = None

try:
    import websockets
except ImportError:  # pragma: no cover
    websockets = None

# Windows-only imports are loaded lazily so --help / config checks work elsewhere.
WIN32_READY = False
try:
    import win32api
    import win32con
    import win32gui
    import winsound

    WIN32_READY = True
except ImportError:
    win32api = win32con = win32gui = winsound = None

try:
    from pynput import keyboard as pynput_keyboard
except ImportError:  # pragma: no cover
    pynput_keyboard = None


DEFAULTS: dict[str, Any] = {
    "base_url": "http://127.0.0.1:8080",
    "token": "",
    "username": "admin",
    "ws_path": "/api/execution/ws",
    "client_name": "ths-agent",
    "version": "0.1.0",
    "dry_run": False,
    "window_title_contains": ["同花顺远航版", "同花顺"],
    "window_activate_timeout_ms": 800,
    "ui_delay_ms": 350,
    "dialog_delay_ms": 500,
    "key_delay_ms": 60,
    "step_delay_ms": 120,
    "open_buy_key": "f1",
    "open_sell_key": "f2",
    "fill_steps": [
        {"action": "paste", "field": "code"},
        {"action": "key", "key": "enter"},
        {"action": "key", "key": "tab"},
        {"action": "paste", "field": "price", "skip_if_missing": True},
        {"action": "key", "key": "tab"},
        {"action": "paste", "field": "shares"},
    ],
    "hotkeys": {
        "fill_buy": "<ctrl>+<alt>+b",
        "fill_sell": "<ctrl>+<alt>+s",
        "skip": "<ctrl>+<alt>+n",
        "done": "<ctrl>+<alt>+d",
        "pause_toggle": "<ctrl>+<alt>+p",
    },
}

ACTIVE_STATUSES = {"pending", "received", "filling"}


def log(message: str) -> None:
    stamp = time.strftime("%H:%M:%S")
    print(f"[{stamp}] {message}", flush=True)


def beep_new_intent() -> None:
    if WIN32_READY:
        try:
            winsound.MessageBeep(winsound.MB_ICONASTERISK)
            return
        except Exception:
            pass
    try:
        print("\a", end="", flush=True)
    except Exception:
        pass


def virtual_key(name: str) -> int:
    key = name.strip().lower()
    mapping = {
        "ctrl": win32con.VK_CONTROL,
        "control": win32con.VK_CONTROL,
        "alt": win32con.VK_MENU,
        "menu": win32con.VK_MENU,
        "shift": win32con.VK_SHIFT,
        "enter": win32con.VK_RETURN,
        "return": win32con.VK_RETURN,
        "tab": win32con.VK_TAB,
        "esc": win32con.VK_ESCAPE,
        "escape": win32con.VK_ESCAPE,
        "space": win32con.VK_SPACE,
        "up": win32con.VK_UP,
        "down": win32con.VK_DOWN,
        "left": win32con.VK_LEFT,
        "right": win32con.VK_RIGHT,
        "home": win32con.VK_HOME,
        "end": win32con.VK_END,
        "backspace": win32con.VK_BACK,
        "delete": win32con.VK_DELETE,
        "del": win32con.VK_DELETE,
    }
    if key in mapping:
        return int(mapping[key])
    if len(key) == 1 and key.isalnum():
        return ord(key.upper())
    if key.startswith("f") and key[1:].isdigit():
        n = int(key[1:])
        if 1 <= n <= 12:
            return win32con.VK_F1 + (n - 1)
    raise ValueError(f"unsupported key name: {name}")


def press_key_names(combo: str, key_delay_ms: int) -> None:
    if not WIN32_READY:
        raise RuntimeError("Windows key simulation is unavailable on this platform")
    vks = [virtual_key(part) for part in combo.split("+") if part.strip()]
    if not vks:
        return
    delay = max(0.0, key_delay_ms / 1000.0)
    for vk in vks:
        win32api.keybd_event(vk, 0, 0, 0)
        time.sleep(delay / 2)
    for vk in reversed(vks):
        win32api.keybd_event(vk, 0, win32con.KEYEVENTF_KEYUP, 0)
        time.sleep(delay / 2)


def release_modifiers(key_delay_ms: int) -> None:
    """Release modifier keys still physically held after a global hotkey."""
    if not WIN32_READY:
        return
    delay = max(0.0, key_delay_ms / 1000.0)
    for vk in (win32con.VK_CONTROL, win32con.VK_MENU, win32con.VK_SHIFT):
        win32api.keybd_event(vk, 0, win32con.KEYEVENTF_KEYUP, 0)
        time.sleep(delay / 4)


def paste_clipboard(text: str, key_delay_ms: int) -> None:
    if pyperclip is None:
        raise RuntimeError("缺少 pyperclip，请先执行 pip install -r requirements.txt")
    pyperclip.copy(text)
    time.sleep(0.05)
    press_key_names("ctrl+v", key_delay_ms)


def find_window(title_keywords: list[str]) -> tuple[int, str] | None:
    if not WIN32_READY or win32gui is None:
        return None
    keywords = [k.lower() for k in title_keywords if k]
    matches: list[tuple[int, int, str]] = []

    def enum(hwnd: int, _extra: Any) -> None:
        if not win32gui.IsWindowVisible(hwnd):
            return
        title = win32gui.GetWindowText(hwnd) or ""
        if not title:
            return
        lowered = title.lower()
        if any(k in lowered for k in keywords):
            try:
                left, top, right, bottom = win32gui.GetWindowRect(hwnd)
                area = max(0, right - left) * max(0, bottom - top)
            except Exception:
                area = 0
            matches.append((area, hwnd, title))

    win32gui.EnumWindows(enum, None)
    if not matches:
        return None
    matches.sort(reverse=True)
    _, hwnd, title = matches[0]
    return hwnd, title


def activate_window(title_keywords: list[str]) -> str:
    if not WIN32_READY or win32gui is None:
        raise RuntimeError("Windows 窗口操作仅在 Windows 上可用")
    found = find_window(title_keywords)
    if not found:
        raise RuntimeError(f"未找到包含关键词的窗口：{title_keywords}")
    hwnd, title = found
    try:
        if win32gui.IsIconic(hwnd):
            win32gui.ShowWindow(hwnd, win32con.SW_RESTORE)
        else:
            win32gui.ShowWindow(hwnd, win32con.SW_SHOW)
        # Alt key taps help bypass Windows' foreground lock in many cases.
        win32api.keybd_event(win32con.VK_MENU, 0, 0, 0)
        time.sleep(0.03)
        win32api.keybd_event(win32con.VK_MENU, 0, win32con.KEYEVENTF_KEYUP, 0)
        win32gui.SetForegroundWindow(hwnd)
    except Exception as exc:
        raise RuntimeError(f"激活同花顺窗口失败（标题：{title}）：{exc}") from exc
    return title


def list_windows() -> None:
    if not WIN32_READY or win32gui is None:
        print("--list-windows 仅在 Windows 上可用")
        return
    rows: list[tuple[str, str]] = []

    def enum(hwnd: int, _extra: Any) -> None:
        if not win32gui.IsWindowVisible(hwnd):
            return
        title = win32gui.GetWindowText(hwnd) or ""
        if title:
            try:
                cls = win32gui.GetClassName(hwnd)
            except Exception:
                cls = ""
            rows.append((title, cls))

    win32gui.EnumWindows(enum, None)
    for title, cls in rows:
        print(f"{title}  [{cls}]")


def login(base_url: str, username: str, password: str) -> str:
    url = base_url.rstrip("/") + "/api/login"
    payload = json.dumps({"username": username, "password": password}).encode("utf-8")
    req = urllib.request.Request(
        url,
        data=payload,
        method="POST",
        headers={"Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            data = json.load(resp)
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"登录服务端失败 HTTP {exc.code}: {body}") from exc
    except Exception as exc:
        raise RuntimeError(f"连接服务端失败：{exc}") from exc
    token = str(data.get("token", "")).strip()
    if not token:
        raise RuntimeError("服务端登录响应缺少 token")
    return token


def ws_url(base_url: str, ws_path: str) -> str:
    base = base_url.rstrip("/")
    if base.startswith("https://"):
        base = "wss://" + base[len("https://") :]
    elif base.startswith("http://"):
        base = "ws://" + base[len("http://") :]
    path = ws_path if ws_path.startswith("/") else "/" + ws_path
    return base + path



def prompt_fill_details(intent: dict[str, Any]) -> tuple[float | None, int]:
    """Ask for the actual fill price and shares after the human submits."""
    default_price = intent.get("limit_price")
    if default_price is not None:
        try:
            default_price = float(default_price)
        except (TypeError, ValueError):
            default_price = None
    default_shares = int(intent.get("shares") or 0)
    already_shares = int(intent.get("filled_shares") or 0)
    code = intent.get("code", "")
    intent_id = intent.get("id", "")
    try:
        import tkinter as tk
        from tkinter import simpledialog

        root = tk.Tk()
        root.withdraw()
        try:
            root.attributes("-topmost", True)
        except Exception:
            pass
        price = simpledialog.askfloat(
            "记录实际成交价",
            f"执行单 #{intent_id} {code}\n请输入实际成交价（元）：",
            initialvalue=default_price,
            minvalue=0.001,
            parent=root,
        )
        if price is None:
            root.destroy()
            return None, 0
        shares = simpledialog.askinteger(
            "记录累计实际成交数量",
            f"执行单 #{intent_id} {code}（计划 {default_shares} 股，已记录 {already_shares} 股）\n"
            "请输入累计实际成交数量（含此前分笔，股）：",
            initialvalue=default_shares if default_shares > 0 else None,
            minvalue=1,
            parent=root,
        )
        root.destroy()
        if shares is None:
            return None, 0
        return float(price), int(shares)
    except Exception as exc:
        log(f"弹窗不可用（{exc}），回退到限价/计划数量")
        if default_price is None:
            return None, 0
        return float(default_price), max(1, default_shares)


class ThsAgent:
    def __init__(self, cfg: dict[str, Any], dry_run: bool | None = None):
        self.cfg = cfg
        if dry_run is not None:
            self.cfg["dry_run"] = bool(dry_run)
        self.token = (os.environ.get("GL_AGENT_TOKEN") or cfg.get("token") or "").strip()
        self.password = os.environ.get("GL_AGENT_PASSWORD") or ""
        self.intents: dict[int, dict[str, Any]] = {}
        self.current_id: int | None = None
        self.ws: Any = None
        self.loop: asyncio.AbstractEventLoop | None = None
        self.paused = False
        self.ui_lock = threading.Lock()
        self.stop_event = threading.Event()
        self._beeped_ids: set[int] = set()

    # ---- networking ---------------------------------------------------
    def ensure_password(self) -> None:
        username = str(self.cfg.get("username") or "").strip()
        if not username:
            raise RuntimeError("未配置 token，且 username 为空，无法登录")
        if not self.password:
            self.password = getpass.getpass(f"观澜登录密码（{username}）：")
        if not self.password:
            raise RuntimeError("密码为空，无法登录")

    def refresh_token(self) -> None:
        self.ensure_password()
        self.token = login(
            str(self.cfg.get("base_url")),
            str(self.cfg.get("username")),
            self.password,
        )
        log("已通过账号密码获取服务端会话 token")

    def ensure_token(self) -> None:
        if not self.token:
            self.refresh_token()

    async def send_json(self, payload: dict[str, Any]) -> None:
        if self.ws is None:
            raise RuntimeError("WebSocket 尚未连接")
        await self.ws.send(json.dumps(payload, ensure_ascii=False))

    async def ack(
        self,
        intent_id: int,
        status: str,
        message: str = "",
        filled_price: float | None = None,
        filled_shares: int = 0,
    ) -> None:
        payload: dict[str, Any] = {
            "type": "ack",
            "intent_id": intent_id,
            "status": status,
            "message": message,
            "client": str(self.cfg.get("client_name")),
            "version": str(self.cfg.get("version")),
        }
        if filled_price is not None:
            payload["filled_price"] = filled_price
        if filled_shares > 0:
            payload["filled_shares"] = filled_shares
        try:
            await self.send_json(payload)
            extra = f"，实际成交 {filled_shares} 股 @ {filled_price}" if filled_price is not None else ""
            log(f"已回执 #{intent_id} -> {status}" + (f"（{message}）" if message else "") + extra)
        except Exception as exc:
            log(f"回执失败 #{intent_id} -> {status}: {exc}")

    async def connect_once(self) -> None:
        self.ensure_token()
        headers = {"Authorization": f"Bearer {self.token}"}
        url = ws_url(str(self.cfg.get("base_url")), str(self.cfg.get("ws_path")))
        kwargs: dict[str, Any] = {}
        try:
            params = inspect.signature(websockets.connect).parameters
            if "additional_headers" in params:
                kwargs["additional_headers"] = headers
            elif "extra_headers" in params:
                kwargs["extra_headers"] = headers
            else:
                kwargs["additional_headers"] = headers
        except Exception:
            kwargs["additional_headers"] = headers
        log(f"连接 {url} ...")
        async with websockets.connect(url, ping_interval=20, ping_timeout=20, **kwargs) as ws:
            self.ws = ws
            log("已连接服务端（服务端主动推送）")
            async for raw in ws:
                try:
                    message = json.loads(raw)
                except Exception:
                    continue
                await self.handle_message(message)
        self.ws = None

    async def run_ws(self) -> None:
        if websockets is None:
            raise RuntimeError("缺少 websockets，请先执行 pip install -r requirements.txt")
        backoff = 1.0
        while not self.stop_event.is_set():
            try:
                await self.connect_once()
                backoff = 1.0
            except asyncio.CancelledError:
                raise
            except Exception as exc:
                log(f"连接断开/失败：{exc}")
                # If a saved token expired, retry once with a fresh login.
                if self.password:
                    try:
                        self.refresh_token()
                    except Exception as login_exc:
                        log(f"重新登录失败：{login_exc}")
            await asyncio.sleep(backoff)
            backoff = min(backoff * 1.8, 15.0)

    # ---- event handling ----------------------------------------------
    def format_intent(self, intent: dict[str, Any]) -> str:
        side = "买入" if intent.get("side") == "buy" else "卖出"
        code = intent.get("code", "")
        name = intent.get("name", "")
        shares = intent.get("shares", 0)
        if intent.get("price_mode") == "limit" and intent.get("limit_price") is not None:
            price = f"限价 {intent.get('limit_price')}"
        else:
            price = "价格手填"
        reason = intent.get("reason") or ""
        return f"#{intent.get('id')} {side} {code} {name} | {shares} 股 | {price}" + (
            f" | {reason}" if reason else ""
        )

    async def handle_message(self, message: dict[str, Any]) -> None:
        kind = message.get("type")
        if kind == "snapshot":
            fresh: dict[int, dict[str, Any]] = {}
            for intent in message.get("intents") or []:
                if intent.get("status") in ACTIVE_STATUSES:
                    fresh[int(intent["id"])] = intent
            self.intents = fresh
            if self.current_id is not None and self.current_id not in self.intents:
                self.current_id = None
            log(f"已同步待执行清单（{len(self.intents)} 单）")
            for intent in self.intents.values():
                if int(intent["id"]) not in self._beeped_ids:
                    self.on_new_intent(intent)
            return
        if kind == "intent":
            intent = message.get("intent")
            if not isinstance(intent, dict) or "id" not in intent:
                return
            intent_id = int(intent["id"])
            status = str(intent.get("status", ""))
            if status in ACTIVE_STATUSES:
                is_new = intent_id not in self.intents
                self.intents[intent_id] = intent
                if is_new:
                    self.on_new_intent(intent)
                else:
                    log(f"更新 {self.format_intent(intent)} -> {status}")
            else:
                self.intents.pop(intent_id, None)
                if self.current_id == intent_id:
                    self.current_id = None
                log(f"执行单 {self.format_intent(intent)} -> {status}")
            return
        if kind == "pong":
            return

    def on_new_intent(self, intent: dict[str, Any]) -> None:
        self._beeped_ids.add(int(intent["id"]))
        log("收到新执行单：" + self.format_intent(intent))
        hotkeys = self.cfg.get("hotkeys", {})
        log(
            f"按 {hotkeys.get('fill_buy')} 填买入单 / {hotkeys.get('fill_sell')} 填卖出单；"
            f"{hotkeys.get('done')} 标记已人工成交；{hotkeys.get('skip')} 跳过"
        )
        beep_new_intent()

    # ---- hotkey actions ----------------------------------------------
    def schedule(self, coro: Any) -> None:
        if self.loop is None:
            return
        asyncio.run_coroutine_threadsafe(coro, self.loop)

    def on_fill_hotkey(self, side: str) -> None:
        self.schedule(self.handle_fill(side))

    def on_done_hotkey(self) -> None:
        self.schedule(self.handle_mark("filled"))

    def on_skip_hotkey(self) -> None:
        self.schedule(self.handle_mark("skipped"))

    def on_pause_hotkey(self) -> None:
        self.paused = not self.paused
        log("已暂停填单（仍接收推送）" if self.paused else "已恢复填单")

    def select_intent(self, side: str) -> dict[str, Any] | None:
        candidates = [
            intent
            for intent in self.intents.values()
            if intent.get("status") in {"pending", "received"} and intent.get("side") == side
        ]
        if not candidates:
            return None
        candidates.sort(key=lambda item: int(item["id"]))
        return candidates[0]

    async def handle_fill(self, side: str) -> None:
        if self.paused:
            log("当前已暂停，未执行填单（按暂停热键恢复）")
            return
        if self.current_id is not None and self.current_id in self.intents:
            current = self.intents[self.current_id]
            log(
                "已有待人工确认的执行单 "
                + self.format_intent(current)
                + f"，请先按完成/跳过（{self.cfg.get('hotkeys', {}).get('done')} / {self.cfg.get('hotkeys', {}).get('skip')}）"
            )
            return
        intent = self.select_intent(side)
        if intent is None:
            label = "买入" if side == "buy" else "卖出"
            log(f"没有待填的{label}单")
            return
        intent_id = int(intent["id"])
        self.current_id = intent_id
        await self.ack(intent_id, "received", "agent 已接收，准备填单")
        log("开始填单：" + self.format_intent(intent))
        try:
            await asyncio.to_thread(self.fill_intent_sync, intent)
        except Exception as exc:
            log(f"填单失败 #{intent_id}：{exc}")
            self.current_id = None
            await self.ack(intent_id, "failed", str(exc))
            return
        if intent_id not in self.intents:
            log(f"执行单 #{intent_id} 在填单期间已取消/结束，忽略本次填单结果")
            return
        self.intents[intent_id]["status"] = "filling"
        await self.ack(intent_id, "filling", "已填单，停在提交前，等待人工确认")
        log(
            "已停在最终提交前。请在同花顺中核对代码/价格/数量并人工点击买入或卖出；"
            f"成交后按 {self.cfg.get('hotkeys', {}).get('done')} 标记完成。"
        )

    async def handle_mark(self, status: str) -> None:
        target_id = self.current_id
        if target_id is None or target_id not in self.intents:
            filling = [intent for intent in self.intents.values() if intent.get("status") == "filling"]
            if filling:
                filling.sort(key=lambda item: int(item["id"]))
                target_id = int(filling[0]["id"])
            else:
                log("没有待确认的执行单")
                return
        intent = self.intents.get(target_id, {"id": target_id})
        label = "已人工确认成交" if status == "filled" else "已跳过"
        filled_price: float | None = None
        filled_shares = 0
        if status == "filled":
            filled_price, filled_shares = await asyncio.to_thread(prompt_fill_details, intent)
            if filled_price is None or filled_shares <= 0:
                log("已取消记录实际成交（执行单仍在待确认列表）")
                return
        self.current_id = None
        self.intents.pop(target_id, None)
        await self.ack(target_id, status, label, filled_price, filled_shares)
        extra = f"（实际 {filled_shares} 股 @ {filled_price}）" if filled_price is not None else ""
        log(f"执行单 {self.format_intent(intent)} -> {label}{extra}")

    # ---- Windows UI automation ---------------------------------------
    def fill_intent_sync(self, intent: dict[str, Any]) -> None:
        with self.ui_lock:
            cfg = self.cfg
            dry_run = bool(cfg.get("dry_run"))
            steps = list(cfg.get("fill_steps") or DEFAULTS["fill_steps"])
            side = str(intent.get("side"))
            values = {
                "code": str(intent.get("code", "")),
                "price": "",
                "shares": str(intent.get("shares", "")),
            }
            if intent.get("price_mode") == "limit" and intent.get("limit_price") is not None:
                values["price"] = str(intent.get("limit_price"))
            open_key = cfg.get("open_sell_key") if side == "sell" else cfg.get("open_buy_key")
            key_delay = int(cfg.get("key_delay_ms", 60))
            step_delay = max(0.0, int(cfg.get("step_delay_ms", 120)) / 1000.0)

            if dry_run:
                log("[演练模式] 不会操作同花顺窗口")
                log(f"[演练模式] 将按 {open_key} 打开{'卖出' if side == 'sell' else '买入'}界面")
                for step in steps:
                    action = step.get("action")
                    if action == "paste":
                        field = str(step.get("field", ""))
                        value = values.get(field, "")
                        if not value and step.get("skip_if_missing", True):
                            log(f"[演练模式] 跳过字段 {field}（无值）")
                        else:
                            log(f"[演练模式] 粘贴 {field} = {value}")
                    elif action == "key":
                        log(f"[演练模式] 按键 {step.get('key')}")
                return

            title = activate_window(list(cfg.get("window_title_contains") or []))
            log(f"已激活窗口：{title}")
            time.sleep(max(0.0, int(cfg.get("window_activate_timeout_ms", 800)) / 1000.0))
            release_modifiers(key_delay)
            if not open_key:
                raise RuntimeError("未配置 open_buy_key / open_sell_key")
            press_key_names(str(open_key), key_delay)
            time.sleep(max(0.0, int(cfg.get("dialog_delay_ms", 500)) / 1000.0))
            time.sleep(max(0.0, int(cfg.get("ui_delay_ms", 350)) / 1000.0))
            for step in steps:
                action = step.get("action")
                if action == "paste":
                    field = str(step.get("field", ""))
                    value = values.get(field, "")
                    if not value:
                        if step.get("skip_if_missing", True):
                            continue
                        raise RuntimeError(f"字段 {field} 无可用值")
                    paste_clipboard(value, key_delay)
                elif action == "key":
                    press_key_names(str(step.get("key", "")), key_delay)
                else:
                    raise RuntimeError(f"不支持的 fill_steps 动作：{action}")
                time.sleep(step_delay)


# ---- global hotkeys ---------------------------------------------------

def start_hotkeys(agent: ThsAgent) -> Any:
    if pynput_keyboard is None:
        raise RuntimeError("缺少 pynput，请先执行 pip install -r requirements.txt")
    hotkeys = agent.cfg.get("hotkeys") or DEFAULTS["hotkeys"]
    mapping = {
        hotkeys.get("fill_buy", DEFAULTS["hotkeys"]["fill_buy"]): lambda: agent.on_fill_hotkey("buy"),
        hotkeys.get("fill_sell", DEFAULTS["hotkeys"]["fill_sell"]): lambda: agent.on_fill_hotkey("sell"),
        hotkeys.get("done", DEFAULTS["hotkeys"]["done"]): agent.on_done_hotkey,
        hotkeys.get("skip", DEFAULTS["hotkeys"]["skip"]): agent.on_skip_hotkey,
        hotkeys.get("pause_toggle", DEFAULTS["hotkeys"]["pause_toggle"]): agent.on_pause_hotkey,
    }
    listener = pynput_keyboard.GlobalHotKeys(mapping)
    listener.start()
    log("全局热键已启用：" + " | ".join(f"{k}={v}" for k, v in {
        "填买入": hotkeys.get("fill_buy"),
        "填卖出": hotkeys.get("fill_sell"),
        "完成": hotkeys.get("done"),
        "跳过": hotkeys.get("skip"),
        "暂停": hotkeys.get("pause_toggle"),
    }.items()))
    return listener


def load_config(path: Path) -> dict[str, Any]:
    if not path.exists():
        raise SystemExit(
            f"配置文件不存在：{path}\n请复制 config.example.json 为 config.json 并填写 base_url / username。"
        )
    data = json.loads(path.read_text(encoding="utf-8"))
    merged = dict(DEFAULTS)
    for key, value in data.items():
        if key == "hotkeys" and isinstance(value, dict):
            merged["hotkeys"] = {**DEFAULTS["hotkeys"], **value}
        else:
            merged[key] = value
    return merged


async def run(agent: ThsAgent) -> None:
    agent.loop = asyncio.get_running_loop()
    listener = start_hotkeys(agent)
    try:
        await agent.run_ws()
    finally:
        try:
            listener.stop()
        except Exception:
            pass
        if agent.ws is not None:
            try:
                await agent.ws.close()
            except Exception:
                pass


def main() -> None:
    parser = argparse.ArgumentParser(description="观澜 Windows 同花顺半自动执行 Agent")
    parser.add_argument("--config", default="config.json", help="配置文件路径（默认 config.json）")
    parser.add_argument("--dry-run", action="store_true", help="只演练，不操作同花顺窗口")
    parser.add_argument("--list-windows", action="store_true", help="列出当前可见窗口标题后退出")
    args = parser.parse_args()
    if args.list_windows:
        list_windows()
        return
    cfg = load_config(Path(args.config))
    if not WIN32_READY and not cfg.get("dry_run"):
        print("警告：当前不是 Windows 或无 pywin32，填单会失败；可用 --dry-run 验证连接。")
    agent = ThsAgent(cfg, dry_run=True if args.dry_run else None)
    try:
        asyncio.run(run(agent))
    except KeyboardInterrupt:
        log("已退出")


if __name__ == "__main__":
    main()
