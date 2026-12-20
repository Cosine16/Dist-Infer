import json
import os
import sys
import tkinter as tk
from collections import deque
from pathlib import Path
from queue import SimpleQueue
from threading import Event, Thread
from tkinter import ttk, filedialog
from tkinter.scrolledtext import ScrolledText

import client
import diagnostics as diag
import models
import nodes
from processes import ROOT, Services, prepare, read

BG, CARD, INK, MUTED, BLUE = "#edf4f9", "#fcfdfe", "#19232c", "#53616e", "#0067b8"
FONT = "Microsoft YaHei UI"
PAGES = ("运行概览", "节点设置", "本机模型", "下载模型", "存储位置", "启动器", "调度器", "推理服务")
SELECTION = ROOT / "selection.json"


def label(parent, text, size=10, color=INK, bold=False, **kwargs):
    return tk.Label(parent, text=text, bg=parent["bg"], fg=color, anchor="w",
                    font=(FONT, size, "bold" if bold else "normal"), **kwargs)


def button(parent, text, command, enabled=True, primary=False):
    bg = BLUE if primary and enabled else "#f2f5f8"
    widget = tk.Button(parent, text=text, command=command, font=(FONT, 10),
                       relief="flat", bd=0, padx=15, pady=6, bg=bg,
                       fg="white" if bg == BLUE else INK, activebackground="#d8e9f7",
                       disabledforeground="#84919c", state="normal" if enabled else "disabled",
                       cursor="hand2" if enabled else "")
    widget.pack(side="right", padx=(7, 0))
    return widget


class Launcher:
    def __init__(self, root):
        self.root = root
        root.title("Dist-Infer · 分布式推理")
        root.protocol("WM_DELETE_WINDOW", self.close)
        root.geometry("1020x660")
        root.minsize(900, 550)
        root.configure(bg=BG)
        root.option_add("*Font", (FONT, 10))
        self.services = Services()
        self.events = SimpleQueue()
        self.cancel = Event()
        self.session = 0
        self.running = self.busy = self.closing = self.asking = False
        self.api = self.pin = self.count = None
        self.answer = self.notice = ""
        self.status = "未启动"
        self.logs = {key: deque(maxlen=200) for key in PAGES[5:]}
        self.cfg = read(nodes.BUNDLE / "config.example.json")
        self.invalid = False
        try:
            if (ROOT / "config.json").exists():
                self.cfg.update(read(ROOT / "config.json"))
            self.cfg.update(nodes.settings(self.cfg))
            models.restore()
        except (ValueError, TypeError, OSError) as exc:
            self.invalid = True
            diag.error("读取配置失败", exc)
            self.status = "请检查本机配置"
        self.host = self.cfg["role"] == "host"
        self.node_role = tk.StringVar(value="主机" if self.host else "工作机")
        self.bind = tk.StringVar(value=self.cfg["bind"])
        self.port = tk.StringVar(value=str(self.cfg["port"]))
        self.api_port = tk.StringVar(value=str(self.cfg.get("api_port", 8080)))
        self.peers = tk.StringVar(value=self.cfg.get("peers", ""))
        self.catalog = self.cfg["downloads"]
        self.repo = tk.StringVar(value=next(iter(self.catalog), ""))
        self.source = tk.StringVar(value="官方")
        self.proxy = tk.StringVar(value=self.cfg["proxy"])
        self.advanced = False
        self.external = (ROOT / self.cfg["model"]).resolve()
        self.selected = self.external if self.external.is_file() else None
        self.managed = False
        try:
            if SELECTION.exists():
                saved = read(SELECTION)
                path = Path(saved["path"])
                self.managed = saved["managed"]
                if not self.managed:
                    self.external = path
                if path.is_file() and (not self.managed or models.owned(path)):
                    self.selected = path
                else:
                    self.selected = None
                    self.notice = "上次的模型已移动或不可用，请重新选择。"
        except (OSError, ValueError, TypeError, KeyError) as exc:
            diag.error("读取模型选择失败", exc)
            self.managed = False
        if not self.selected:
            self.selected = next((p for p in models.entries() if models.owned(p)), None)
            self.managed = bool(self.selected)

        self.nav = tk.Frame(root, bg=BG, width=210)
        self.nav.pack(side="left", fill="y", padx=(14, 18), pady=22)
        self.nav.pack_propagate(False)
        label(self.nav, "Dist-Infer", 16, bold=True).pack(anchor="w", padx=12, pady=(0, 20))
        self.links = {}
        for key in PAGES:
            if key in ("本机模型", "启动器"):
                group = "模型与存储" if key == "本机模型" else "日志查看"
                label(self.nav, group, 9, MUTED).pack(anchor="w", padx=14, pady=(20, 5))
            row = tk.Frame(self.nav, bg=BG)
            row.pack(fill="x", pady=2)
            stripe = tk.Frame(row, width=4, bg=BG)
            stripe.pack(side="left", fill="y", pady=8)
            link = label(row, key, 11, cursor="hand2", padx=12, pady=9)
            link.pack(fill="x")
            link.bind("<Button-1>", lambda _, k=key: self.show(k))
            self.links[key] = row, stripe, link

        main = tk.Frame(root, bg=BG)
        main.pack(fill="both", expand=True, padx=(0, 24), pady=23)
        self.heading = label(main, "", 17, bold=True)
        self.heading.pack(fill="x", pady=(0, 15))
        self.message = label(main, "", 10, BLUE, wraplength=610, justify="left")
        self.message.pack(side="bottom", fill="x", pady=(8, 0))
        self.canvas = tk.Canvas(main, bg=BG, highlightthickness=0)
        self.scroll = ttk.Scrollbar(main, command=self.canvas.yview)
        self.canvas.configure(yscrollcommand=self.scroll.set)
        self.canvas.pack(side="left", fill="both", expand=True)
        self.body = tk.Frame(self.canvas, bg=BG)
        window = self.canvas.create_window(0, 0, anchor="nw", window=self.body)
        self.canvas.bind("<Configure>", lambda e: self.canvas.itemconfigure(window, width=e.width))
        self.body.bind("<Configure>", self.resize)
        root.bind_all("<MouseWheel>", self.wheel, add="+")
        diag.log("启动器已打开")
        self.show("运行概览")
        self.tick()

    def resize(self, event):
        self.canvas.configure(scrollregion=self.canvas.bbox("all"))
        if event.height > self.canvas.winfo_height():
            self.scroll.pack(side="right", fill="y")
        else:
            self.scroll.pack_forget()

    def wheel(self, event):
        if self.scroll.winfo_ismapped() and not isinstance(event.widget, tk.Text):
            self.canvas.yview_scroll(-int(event.delta / 120), "units")

    @property
    def idle(self):
        return not (self.running or self.busy or self.services.children)

    def row(self, title, description):
        box = tk.Frame(self.body, bg=CARD, highlightbackground="#dce4eb", highlightthickness=1)
        box.pack(fill="x", pady=(0, 6))
        actions = tk.Frame(box, bg=CARD)
        actions.pack(side="right", padx=(6, 16))
        left = tk.Frame(box, bg=CARD)
        left.pack(side="left", fill="x", expand=True, padx=(17, 0), pady=14)
        for text, size, color in ((title, 11, INK), (description, 9, MUTED)):
            item = label(left, text, size, color, wraplength=370, justify="left")
            item.pack(fill="x")
            item.bind("<Configure>", lambda e: e.widget.configure(wraplength=max(100, e.width - 4)))
        return actions

    def show(self, page=None):
        if page:
            self.page = page
            self.canvas.yview_moveto(0)
        for key, (row, stripe, link) in self.links.items():
            bg = "#deE8f0" if key == self.page else BG
            row.configure(bg=bg)
            link.configure(bg=bg)
            stripe.configure(bg=BLUE if key == self.page else BG)
        self.heading.configure(text=self.page if self.page not in self.logs else "日志查看  /  " + self.page)
        self.message.configure(text=self.notice)
        for widget in self.body.winfo_children():
            widget.destroy()
        if self.page in self.logs:
            self.log_page()
        else:
            {"运行概览": self.home, "节点设置": self.node_page, "本机模型": self.library, "下载模型": self.download_page,
             "存储位置": self.storage}[self.page]()

    def node_page(self):
        state = "normal" if self.idle else "disabled"
        actions = self.row("本机角色", "主机运行调度器和本地推理，工作机只运行推理。停止服务后可修改。")
        combo = ttk.Combobox(actions, textvariable=self.node_role, values=("主机", "工作机"),
                             state="readonly" if self.idle else "disabled", width=14)
        combo.pack()
        combo.bind("<<ComboboxSelected>>", lambda _: self.show())

        def field(title, note, value, width=15):
            actions = self.row(title, note)
            ttk.Entry(actions, textvariable=value, width=width, state=state).pack()

        field("推理端口", "主机和工作机均可使用 8081。", self.port)
        if self.node_role.get() == "主机":
            field("调度器端口", "管理面板和问答接口仅监听 127.0.0.1。", self.api_port)
            field("工作机地址", "留空即单机。填写工作机专网 IPv4:端口，多台用英文逗号隔开。", self.peers, 28)
        else:
            field("监听地址", "默认仅本机访问。双机填写本机专网 IPv4，仅允许可信主机连接。", self.bind, 20)
        actions = self.row("静态接入", "保存后下次启动生效。主机需填写工作机地址，两端选用相同模型。不会自动注册或修改防火墙。")
        button(actions, "保存设置", self.save_node, self.idle, True)

    def save_node(self):
        if not self.idle:
            return
        host = self.node_role.get() == "主机"
        try:
            node = nodes.validate("host" if host else "worker", "127.0.0.1" if host else self.bind.get(),
                                  self.port.get(), self.api_port.get() if host else 8080, self.peers.get())
            nodes.save(node)
        except (OSError, ValueError) as exc:
            diag.error("节点设置保存失败", exc)
            self.message.configure(text="请检查专网地址、端口范围、重复项及目录写权限。")
            return
        self.cfg.update(node)
        self.host = host
        self.bind.set(node["bind"])
        self.peers.set(node["peers"])
        self.api_port.set(str(node["api_port"]))
        self.notice = "已保存节点设置。启动后使用静态后端列表。"
        diag.log("已保存节点设置")
        self.show("运行概览")

    def home(self):
        role = "主机 · 推理服务与调度器" if self.host else "工作机 · 推理服务"
        actions = self.row("本机服务", role + "  /  " + self.status)
        active = self.running or bool(self.services.children)
        button(actions, "停止" if active else "启动", self.toggle_run,
               not self.busy and (active or (bool(self.selected) and not self.invalid)), True)
        if self.selected:
            actions = self.row("当前模型", self.selected.name)
            button(actions, "更换", lambda: self.show("本机模型"), self.idle)
        else:
            actions = self.row("尚未选择模型", "选择一个本机 GGUF 文件，或先下载推荐模型。")
            button(actions, "下载推荐模型", lambda: self.show("下载模型"), self.idle, True)
            button(actions, "选择文件", self.pick, self.idle)
        if not self.host:
            return
        reason = "启动主机后可查看实例并打开管理面板。" if not self.running else "正在等待本机调度器响应。"
        available = self.count is not None
        ready = available and self.count[0] > 0
        actions = self.row("可用实例", ("调度器报告的可用后端数 / 总数" if available else reason))
        label(actions, f"{self.count[0]} / {self.count[1]}" if available else "—", 13, BLUE).pack()
        actions = self.row("分布式管理面板", "在浏览器中打开本机调度器的 Vue 页面。" if available else reason)
        button(actions, "打开管理面板", self.open_page, available)
        actions = self.row("测试问答", client.QUESTION if ready else "至少有一个可用实例后才能测试。")
        button(actions, "生成中…" if self.asking else "发送测试", self.chat, ready and not self.asking)
        if self.answer:
            self.text_area(self.answer, 7)

    def text_area(self, text, height):
        area = ScrolledText(self.body, height=height, width=1, wrap="word", font=(FONT, 10),
                            bg=CARD, fg=INK, bd=0, padx=12, pady=10)
        area.pack(fill="x")
        area.insert("end", text)
        area.configure(state="disabled")
        return area

    def select(self, path, managed):
        self.selected, self.managed = path, managed
        try:
            SELECTION.write_text(json.dumps({"path": str(path), "managed": managed}), encoding="utf-8")
            self.notice = "已选择模型。"
        except OSError as exc:
            diag.error("保存选择失败", exc)
            self.notice = "当前选择仅本次有效。"
        self.show("运行概览")

    def pick(self):
        filename = filedialog.askopenfilename(filetypes=[("GGUF 模型", "*.gguf")])
        if filename:
            path = Path(filename).resolve()
            try:
                with path.open("rb") as f:
                    if path.suffix.lower() != ".gguf" or f.read(4) != b"GGUF":
                        raise ValueError
                self.external = path
                self.select(path, models.owned(path))
            except (OSError, ValueError) as exc:
                diag.error("选择文件失败", exc)
                self.message.configure(text="请选择可读取的 GGUF 模型文件。")

    def library(self):
        actions = self.row("添加本机模型", "仅记住文件位置，不复制或移动原文件。")
        button(actions, "选择 GGUF 文件", self.pick, self.idle, True)
        button(actions, "下载模型", lambda: self.show("下载模型"))
        paths = list(models.entries())
        has_external = self.external.is_file() and self.external not in paths
        if has_external:
            paths.insert(0, self.external)
        if not paths:
            label(self.body, "此目录还没有模型。", 10, MUTED).pack(anchor="w", pady=18)
        for path in paths:
            try:
                external = has_external and path == self.external
                exists = path.is_file()
                valid = external or models.owned(path)
                size = f"{path.stat().st_size / 1048576:,.1f} MiB · " if exists else ""
                status = "外部文件，受保护" if external else "已下载" if valid else "已变更，受保护" if exists else "文件缺失"
                current = path == self.selected
                actions = self.row(path.name, size + status + (" · 当前模型" if current else ""))
                if not external:
                    button(actions, "删除…", lambda p=path: self.confirm(p),
                           self.idle and (valid or not exists))
                button(actions, "已选择" if current else "使用",
                       lambda p=path, m=not external: self.select(p, m), self.idle and valid and not current)
            except OSError as exc:
                diag.error("读取模型失败", exc)

    def confirm(self, path):
        if not self.idle:
            return
        try:
            data = models.info(path)
        except (OSError, ValueError) as exc:
            diag.error("读取记录失败", exc)
            return
        dialog = tk.Toplevel(self.root)
        dialog.title("删除所选内容")
        dialog.transient(self.root)
        dialog.configure(bg=CARD, padx=24, pady=20)
        label(dialog, path.name, 11, bold=True, wraplength=410).pack(anchor="w")
        label(dialog, "勾选要删除的内容。此操作无法撤销。", 10, MUTED).pack(pady=8)
        flags = []
        for key, desc, present in (("file", "模型文件", models.owned(path)),
                                   ("config", "模型配置（本机别名）", data.get("config")),
                                   ("record", "下载记录", data.get("record"))):
            flag = tk.BooleanVar(value=bool(present) and key != "config")
            flags.append(flag)
            ttk.Checkbutton(dialog, text=desc, variable=flag,
                            state="normal" if present else "disabled").pack(anchor="w", pady=5)

        def apply():
            values = [v.get() for v in flags]
            if not any(values) or not self.idle:
                return
            dialog.destroy()
            try:
                models.remove(path, *values)
                if self.selected == path and not path.exists():
                    self.selected = None
                    self.managed = False
                    SELECTION.unlink(missing_ok=True)
                self.notice = "已删除勾选的内容。"
                diag.log("已删除 · " + "、".join(k for k, v in zip(("文件", "配置", "记录"), values) if v))
            except (ValueError, OSError) as exc:
                diag.error("删除失败", exc)
                self.notice = "无法删除，请检查文件是否已变更或正在使用。"
            self.show()

        controls = tk.Frame(dialog, bg=CARD)
        controls.pack(fill="x", pady=(16, 0))
        button(controls, "确认删除", apply, primary=True)
        button(controls, "取消", dialog.destroy)
        dialog.grab_set()

    def download_page(self):
        actions = self.row("推荐模型", "仅下载到本机，完成后校验 SHA-256 并选中。")
        names = [p.split("/")[-1] for p in self.catalog]
        combo = ttk.Combobox(actions, values=names, width=34, state="readonly" if self.idle else "disabled")
        combo.pack()
        if names:
            combo.current(list(self.catalog).index(self.repo.get()))
            combo.bind("<<ComboboxSelected>>", lambda _: self.repo.set(list(self.catalog)[combo.current()]))
        actions = self.row("下载到本机", str(models.STORE))
        button(actions, "开始下载", self.download, self.idle and bool(names), True)
        actions = self.row("高级选项", "下载源和 HTTP 代理，仅影响模型下载。")
        button(actions, "收起" if self.advanced else "展开", self.more)
        if self.advanced:
            actions = self.row("下载源", "官方源为 Hugging Face，镜像地址在本机配置中设置。")
            ttk.Combobox(actions, values=("官方", "镜像"), textvariable=self.source,
                         state="readonly" if self.idle else "disabled", width=14).pack()
            actions = self.row("代理", "留空沿用系统设置。此处修改仅本次有效。")
            ttk.Entry(actions, textvariable=self.proxy, show="•", width=28,
                      state="normal" if self.idle else "disabled").pack()

    def more(self):
        self.advanced = not self.advanced
        self.show()

    def download(self):
        repo = self.repo.get()
        source = self.cfg["mirror"] if self.source.get() == "镜像" else models.OFFICIAL
        proxy = self.proxy.get().strip()
        self.busy = True
        diag.log("开始下载 · " + self.source.get())
        self.notice = "正在连接下载源…"
        self.show()

        def progress(size):
            self.events.put((self.session, self.progress, size))

        def finished(path):
            self.busy = False
            if self.closing:
                self.close()
            elif path:
                diag.log("下载完成，校验通过")
                self.select(path, True)
            else:
                diag.log("下载失败", level="错误")
                self.notice = "下载失败，请检查同名文件、网络或校验值。"
                self.show()

        self.work(lambda: models.download(repo, self.catalog[repo], source, proxy,
                                          progress, self.cancel, self.cfg["alias"]), finished)

    def progress(self, size):
        self.notice = f"已下载 {size // 1048576} MiB"
        self.message.configure(text=self.notice)

    def storage(self):
        actions = self.row("模型下载目录", str(models.STORE))
        button(actions, "选择目录", self.choose, self.idle)
        self.row("已有文件保持原位", "更改目录不会搬移模型。切回原目录即可继续管理之前的下载。")

    def choose(self):
        folder = filedialog.askdirectory(initialdir=models.STORE, mustexist=True)
        if folder:
            try:
                models.select(Path(folder))
                if self.managed and self.selected.parent != models.STORE:
                    self.selected = None
                    self.managed = False
                    SELECTION.unlink(missing_ok=True)
                diag.log("已切换模型目录")
                self.notice = "已记住新的下载位置。"
            except (OSError, ValueError) as exc:
                diag.error("切换目录失败", exc)
                self.notice = "无法切换目录。"
            self.show()

    def log_page(self):
        desc = {"启动器": "本次窗口的操作与异常。历史日志保存在本机。",
                "调度器": "请求结束后显示分配和耗时。实例按本次出现顺序匿名编号。",
                "推理服务": "仅显示从本机进程输出识别的诊断信息。"}
        actions = self.row("运行日志", desc[self.page])
        button(actions, "打开日志文件夹", self.open_logs)
        self.history = self.text_area("", 17)
        self.render_logs()

    def render_logs(self):
        area = self.history
        area.configure(state="normal")
        area.delete("1.0", "end")
        for level, color in (("信息", BLUE), ("警告", "#925300"), ("错误", "#ad2334")):
            area.tag_configure(level, foreground=color)
        if not self.logs[self.page]:
            area.insert("end", "本次运行尚无相关日志。")
        for line in self.logs[self.page]:
            level = line.split("] [", 1)[1].split("]", 1)[0]
            area.insert("end", line + "\n", level)
        area.see("end")
        area.configure(state="disabled")

    def open_logs(self):
        try:
            os.startfile(diag.LOGS)
        except OSError as exc:
            diag.error("打开日志目录失败", exc)

    def work(self, task, done):
        session = self.session

        def run():
            try:
                result = task()
            except Exception as exc:
                actions = {"started": "启动服务", "stopped": "停止服务", "finished": "下载模型",
                           "show_status": "读取服务状态", "answered": "测试问答"}
                diag.error(actions.get(done.__name__, "后台操作"), exc)
                result = None
            self.events.put((session, done, result))

        Thread(target=run, daemon=True).start()

    def tick(self):
        changed = False
        while not diag.lines.empty():
            source, line = diag.lines.get_nowait()
            self.logs[source].append(line)
            changed |= source == self.page
        if changed:
            self.render_logs()
        while not self.events.empty():
            session, done, result = self.events.get()
            if session == self.session:
                done(result)
        if self.running and any(p.poll() is not None for p in self.services.children):
            self.stop("服务已退出，请检查配置和端口")
        self.root.after(100, self.tick)

    def toggle_run(self):
        if self.running or self.services.children:
            self.stop("已停止")
            return
        self.busy = True
        selected = self.selected
        self.status = "正在启动…"
        self.notice = self.answer = ""
        self.show()

        def launch():
            self.pin = selected.open("rb")
            config = {}
            if self.managed:
                if not models.owned(selected):
                    raise ValueError
                config = models.info(selected).get("config", {})
            commands, api = prepare(selected, config.get("alias"))
            self.services.start(commands)
            return commands[0][:2], api

        self.work(launch, self.started)

    def started(self, result):
        self.busy = False
        if self.closing or not result:
            self.stop("启动失败，请检查配置、文件和端口")
            return
        diag.log("服务进程已启动")
        self.running = True
        (host, port), self.api = result
        self.local = f"http://{host}:{port}"
        self.status = "等待服务就绪"
        self.show()
        self.refresh(self.session)

    def refresh(self, session):
        if session != self.session:
            return
        api, local = self.api, self.local
        if api:
            self.work(lambda: client.status(api[0]), self.show_status)
        else:
            self.work(lambda: client.request(local, "/health"), self.show_status)

    def show_status(self, result):
        previous = self.status, self.count
        if self.api:
            self.count = result
            self.status = "调度器已响应" if result else "等待调度器"
        else:
            ready = isinstance(result, dict) and result.get("status") == "ok"
            self.status = "服务就绪" if ready else "等待模型就绪"
        if previous != (self.status, self.count) and self.page == "运行概览":
            self.show()
        self.root.after(2000, self.refresh, self.session)

    def chat(self):
        self.asking = True
        self.answer = ""
        self.show()
        api = self.api
        self.work(lambda: client.answer(*api), self.answered)

    def answered(self, result):
        self.asking = False
        self.answer = result or "问答失败，请稍后重试。"
        if self.page == "运行概览":
            self.show()

    def open_page(self):
        try:
            os.startfile(self.api[0] + "/")
        except OSError as exc:
            diag.error("打开控制台失败", exc)
            self.message.configure(text="无法打开浏览器，请检查默认应用。")

    def stop(self, message):
        diag.log("请求停止服务")
        self.session += 1
        self.running = self.asking = False
        self.count = None
        self.answer = ""
        self.busy = True
        self.status = "正在停止…"
        self.show()

        def stopped(_):
            self.busy = False
            if self.services.children:
                self.closing = False
                self.status = "停止失败，请重试"
                diag.log(self.status, level="错误")
            else:
                if self.pin:
                    self.pin.close()
                    self.pin = None
                self.status = message
                diag.log(message, level="信息" if message == "已停止" else "错误")
                if self.closing:
                    self.root.destroy()
                    return
            self.show()

        self.work(self.services.stop, stopped)

    def close(self):
        self.closing = True
        self.cancel.set()
        if not self.busy:
            self.stop("已停止")


if __name__ == "__main__":
    window = tk.Tk()
    try:
        diag.setup()
    except OSError as exc:
        diag.error("无法写入持久日志", exc)
    window.report_callback_exception = lambda kind, exc, trace: diag.error("窗口操作失败", exc)
    launcher = Launcher(window)
    if sys.argv[1:] == ["--start"] and launcher.selected and not launcher.invalid:
        launcher.toggle_run()
    window.mainloop()
