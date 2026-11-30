<script lang="ts">
  import { onMount, onDestroy, tick } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import { FitAddon } from "@xterm/addon-fit";
  import { WebLinksAddon } from "@xterm/addon-web-links";
  import "@xterm/xterm/css/xterm.css";
  import {
    ArrowDown,
    ArrowUp,
    Check,
    ClipboardPaste,
    Copy,
    Eraser,
    Eye,
    EyeOff,
    KeyRound,
    Loader2,
    Lock,
    Minus,
    Plus,
    RefreshCw,
    RotateCcw,
    Search,
    ShieldAlert,
    ShieldCheck,
    SlidersHorizontal,
    Terminal as TerminalIcon,
    X,
  } from "@lucide/svelte";
  import { apiUrl } from "../lib/apiPath";
  import ClusterMcpPanel from "../components/ClusterMcpPanel.svelte";

  interface TerminalTarget {
    id: string;
    label: string;
    tag: string;
    description: string;
  }

  interface TerminalUser {
    login: string;
    display_name: string;
    node_name: string;
    ip: string;
    is_owner: boolean;
  }

  interface TerminalStatus {
    enabled: boolean;
    tailscale_verified?: boolean;
    password_configured?: boolean;
    unlocked?: boolean;
    tmux_available?: boolean;
    user?: TerminalUser;
    targets?: TerminalTarget[];
    session_expires_at?: string;
    error?: string;
  }

  type ConnState = "connecting" | "connected" | "closed" | "error";

  interface TabRuntime {
    id: string;
    target: TerminalTarget;
    state: ConnState;
    cols: number;
    rows: number;
    term: Terminal | null;
    fit: FitAddon | null;
    ws: WebSocket | null;
    pingTimer: ReturnType<typeof setInterval> | null;
    resizeObserver: ResizeObserver | null;
    containerEl: HTMLDivElement | null;
  }

  let { visible = true }: { visible?: boolean } = $props();

  let loading = $state(true);
  let status = $state<TerminalStatus | null>(null);
  let errorMsg = $state("");

  // Auth form states
  let passwordInput = $state("");
  let showPassword = $state(false);
  let submitting = $state(false);

  // Change-password modal states
  let changeDialogEl: HTMLDialogElement | null = $state(null);
  let currentPwdInput = $state("");
  let newPwdInput = $state("");
  let showChangePwd = $state(false);
  let changePwdError = $state("");
  let changePwdSuccess = $state("");
  let changingPwd = $state(false);

  // Terminal workspace states
  let viewMode = $state<"terminal" | "mcp">("terminal");
  let persistTmux = $state(true);
  let openTabs = $state<TabRuntime[]>([]);
  let activeTabId = $state<string | null>(null);
  let resettingTarget = $state(false);

  // Terminal UX states: font zoom, toast feedback, right-click context menu, in-terminal search
  const DEFAULT_FONT_SIZE = 13.5;
  const MIN_FONT_SIZE = 10;
  const MAX_FONT_SIZE = 22;
  const FONT_SIZE_STORAGE_KEY = "meridian-terminal-font-size";

  function loadSavedFontSize(): number {
    try {
      const raw = localStorage.getItem(FONT_SIZE_STORAGE_KEY);
      const parsed = raw ? Number(raw) : NaN;
      if (Number.isFinite(parsed) && parsed >= MIN_FONT_SIZE && parsed <= MAX_FONT_SIZE) {
        return parsed;
      }
    } catch {
      // ignore storage errors
    }
    return DEFAULT_FONT_SIZE;
  }

  let fontSize = $state<number>(loadSavedFontSize());
  let toastText = $state("");
  let toastTimer: ReturnType<typeof setTimeout> | null = null;

  const isMac =
    typeof navigator !== "undefined" &&
    /mac|iphone|ipad|ipod/i.test(
      (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform ||
        navigator.platform ||
        navigator.userAgent
    );

  interface ContextMenuState {
    open: boolean;
    x: number;
    y: number;
    hasSelection: boolean;
  }
  let ctxMenu = $state<ContextMenuState>({ open: false, x: 0, y: 0, hasSelection: false });

  interface SearchMatch {
    row: number;
    col: number;
    len: number;
  }
  let searchOpen = $state(false);
  let searchQuery = $state("");
  let searchCaseSensitive = $state(false);
  let searchMatches = $state<SearchMatch[]>([]);
  let searchIndex = $state(-1);
  let searchInputEl = $state<HTMLInputElement | null>(null);

  const encoder = new TextEncoder();

  function showToast(msg: string): void {
    toastText = msg;
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toastText = "";
      toastTimer = null;
    }, 1600);
  }

  async function copyTextToClipboard(text: string): Promise<boolean> {
    if (!text) return false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch {
      // fallback below
    }
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.left = "-9999px";
      ta.style.top = "0";
      document.body.appendChild(ta);
      ta.focus();
      ta.select();
      const ok = document.execCommand("copy");
      document.body.removeChild(ta);
      return ok;
    } catch {
      return false;
    }
  }

  async function copySelectionFromTab(tab: TabRuntime | null, clearAfter = false): Promise<boolean> {
    if (!tab?.term || !tab.term.hasSelection()) return false;
    const text = tab.term.getSelection();
    if (!text) return false;
    const ok = await copyTextToClipboard(text);
    if (ok) {
      if (clearAfter) tab.term.clearSelection();
      showToast(`已复制 ${text.length} 字符`);
    } else {
      showToast("复制失败：浏览器限制剪贴板访问");
    }
    return ok;
  }

  async function pasteClipboardToTab(tab: TabRuntime | null): Promise<void> {
    if (!tab?.term) return;
    try {
      if (!navigator.clipboard?.readText) {
        showToast(`当前页面不支持菜单读取剪贴板，请直接按 ${isMac ? "Cmd+V" : "Ctrl+V"} 粘贴`);
        return;
      }
      const text = await navigator.clipboard.readText();
      if (!text) {
        showToast("剪贴板为空");
        return;
      }
      tab.term.paste(text);
      tab.term.focus();
    } catch {
      showToast(`浏览器拒绝读取剪贴板，请直接按 ${isMac ? "Cmd+V" : "Ctrl+V"} 粘贴`);
    }
  }

  function applyFontSize(next: number): void {
    const clamped = Math.round(Math.min(MAX_FONT_SIZE, Math.max(MIN_FONT_SIZE, next)) * 2) / 2;
    fontSize = clamped;
    try {
      localStorage.setItem(FONT_SIZE_STORAGE_KEY, String(clamped));
    } catch {
      // ignore
    }
    for (const tab of openTabs) {
      if (tab.term) {
        tab.term.options.fontSize = clamped;
        sendResize(tab);
      }
    }
    showToast(`字号 ${clamped}px`);
  }

  function clearActiveTerminal(): void {
    const tab = activeTab;
    if (!tab?.term) return;
    tab.term.clear();
    tab.term.focus();
    showToast("已清屏");
  }

  function sendRawToActive(data: string): void {
    const tab = activeTab;
    if (!tab?.ws || tab.ws.readyState !== WebSocket.OPEN) return;
    tab.ws.send(encoder.encode(data));
    tab.term?.focus();
  }

  function closeContextMenu(): void {
    if (ctxMenu.open) {
      ctxMenu = { ...ctxMenu, open: false };
    }
  }

  function openContextMenu(e: MouseEvent, tab: TabRuntime): void {
    // Allow Shift+Right-click to fall back to native browser menu when desired
    if (e.shiftKey) return;
    e.preventDefault();
    e.stopPropagation();
    const menuW = 216;
    const menuH = 340;
    const x = Math.min(e.clientX, Math.max(8, window.innerWidth - menuW - 8));
    const y = Math.min(e.clientY, Math.max(8, window.innerHeight - menuH - 8));
    ctxMenu = {
      open: true,
      x,
      y,
      hasSelection: Boolean(tab.term?.hasSelection()),
    };
  }

  function computeSearchMatches(tab: TabRuntime | null, q: string, caseSensitive: boolean): SearchMatch[] {
    if (!tab?.term || !q) return [];
    const buf = tab.term.buffer.active;
    const needle = caseSensitive ? q : q.toLowerCase();
    const out: SearchMatch[] = [];
    for (let row = 0; row < buf.length; row++) {
      const line = buf.getLine(row);
      if (!line) continue;
      const raw = line.translateToString(true);
      const hay = caseSensitive ? raw : raw.toLowerCase();
      let pos = 0;
      while (pos <= hay.length - needle.length) {
        const idx = hay.indexOf(needle, pos);
        if (idx === -1) break;
        out.push({ row, col: idx, len: q.length });
        pos = idx + Math.max(1, needle.length);
        if (out.length >= 2000) return out;
      }
    }
    return out;
  }

  function focusSearchMatch(tab: TabRuntime | null, idx: number): void {
    if (!tab?.term || idx < 0 || idx >= searchMatches.length) return;
    const m = searchMatches[idx];
    searchIndex = idx;
    tab.term.select(m.col, m.row, m.len);
    const targetTop = Math.max(0, m.row - Math.floor(tab.term.rows / 3));
    tab.term.scrollToLine(targetTop);
  }

  function runTerminalSearch(direction: 1 | -1 = -1): void {
    const tab = activeTab;
    const matches = computeSearchMatches(tab, searchQuery, searchCaseSensitive);
    searchMatches = matches;
    if (matches.length === 0) {
      searchIndex = -1;
      tab?.term?.clearSelection();
      return;
    }
    // Start from the most recent match (bottom of buffer) when searching freshly
    const startIdx = direction === -1 ? matches.length - 1 : 0;
    focusSearchMatch(tab, startIdx);
  }

  function stepTerminalSearch(delta: 1 | -1): void {
    const tab = activeTab;
    if (!searchQuery) return;
    if (searchMatches.length === 0) {
      runTerminalSearch(delta);
      return;
    }
    const next = (searchIndex + delta + searchMatches.length) % searchMatches.length;
    focusSearchMatch(tab, next);
  }

  async function openSearchBar(): Promise<void> {
    closeContextMenu();
    searchOpen = true;
    const sel = activeTab?.term?.getSelection()?.trim();
    if (sel && !sel.includes("\n") && sel.length <= 120) {
      searchQuery = sel;
    }
    await tick();
    searchInputEl?.focus();
    searchInputEl?.select();
    if (searchQuery) {
      runTerminalSearch(-1);
    }
  }

  function closeSearchBar(): void {
    searchOpen = false;
    searchMatches = [];
    searchIndex = -1;
    activeTab?.term?.clearSelection();
    activeTab?.term?.focus();
  }

  const xtermTheme = {
    background: "#0b0e14",
    foreground: "#e6edf3",
    cursor: "#60a5fa",
    cursorAccent: "#0b0e14",
    selectionBackground: "rgba(96, 165, 250, 0.30)",
    black: "#151a24",
    red: "#f87171",
    green: "#4ade80",
    yellow: "#facc15",
    blue: "#60a5fa",
    magenta: "#c084fc",
    cyan: "#22d3ee",
    white: "#e2e8f0",
    brightBlack: "#64748b",
    brightRed: "#fca5a5",
    brightGreen: "#86efac",
    brightYellow: "#fde047",
    brightBlue: "#93c5fd",
    brightMagenta: "#d8b4fe",
    brightCyan: "#67e8f9",
    brightWhite: "#f8fafc",
  };

  async function fetchStatus(): Promise<void> {
    loading = true;
    errorMsg = "";
    try {
      const res = await fetch(apiUrl("/api/terminal/status"), {
        credentials: "same-origin",
        cache: "no-store",
      });
      const data = (await res.json()) as TerminalStatus;
      status = data;
      if (data.unlocked && data.targets && data.targets.length > 0 && openTabs.length === 0) {
        await openOrSwitchTarget(data.targets[0]);
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "无法获取终端状态";
    } finally {
      loading = false;
    }
  }

  async function handleSetup(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!passwordInput) return;
    submitting = true;
    errorMsg = "";
    try {
      const res = await fetch(apiUrl("/api/terminal/setup"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: passwordInput }),
      });
      const data = await res.json();
      if (!res.ok) {
        errorMsg = data.error || "初始化密码失败";
        return;
      }
      passwordInput = "";
      showPassword = false;
      await fetchStatus();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "网络请求失败";
    } finally {
      submitting = false;
    }
  }

  async function handleUnlock(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!passwordInput) return;
    submitting = true;
    errorMsg = "";
    try {
      const res = await fetch(apiUrl("/api/terminal/unlock"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: passwordInput }),
      });
      const data = await res.json();
      if (!res.ok) {
        errorMsg = data.error || "解锁失败";
        return;
      }
      passwordInput = "";
      showPassword = false;
      await fetchStatus();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "网络请求失败";
    } finally {
      submitting = false;
    }
  }

  async function handleLock(): Promise<void> {
    closeAllTabs();
    try {
      await fetch(apiUrl("/api/terminal/lock"), {
        method: "POST",
        credentials: "same-origin",
      });
    } catch {
      // ignore network error on lock
    }
    await fetchStatus();
  }

  function openChangePasswordDialog(): void {
    currentPwdInput = "";
    newPwdInput = "";
    changePwdError = "";
    changePwdSuccess = "";
    showChangePwd = false;
    changeDialogEl?.showModal();
  }

  function closeChangePasswordDialog(): void {
    changeDialogEl?.close();
  }

  async function handleChangePassword(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    changingPwd = true;
    changePwdError = "";
    changePwdSuccess = "";
    try {
      const res = await fetch(apiUrl("/api/terminal/password"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          current_password: currentPwdInput,
          new_password: newPwdInput,
        }),
      });
      const data = await res.json();
      if (!res.ok) {
        changePwdError = data.error || "修改密码失败";
        return;
      }
      currentPwdInput = "";
      newPwdInput = "";
      changePwdSuccess = "密码已更新，其他终端会话已自动下线。";
      setTimeout(() => closeChangePasswordDialog(), 900);
    } catch (err) {
      changePwdError = err instanceof Error ? err.message : "网络请求失败";
    } finally {
      changingPwd = false;
    }
  }

  function buildWsUrl(targetId: string): string {
    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    const path = apiUrl("/api/terminal/ws");
    const params = new URLSearchParams({
      target: targetId,
      persist: persistTmux && status?.tmux_available ? "1" : "0",
    });
    return `${proto}//${window.location.host}${path}?${params.toString()}`;
  }

  function sendResize(tab: TabRuntime): void {
    if (!tab.term || !tab.fit) return;
    try {
      tab.fit.fit();
    } catch {
      return;
    }
    const cols = tab.term.cols;
    const rows = tab.term.rows;
    tab.cols = cols;
    tab.rows = rows;
    if (tab.ws && tab.ws.readyState === WebSocket.OPEN) {
      tab.ws.send(JSON.stringify({ type: "resize", cols, rows }));
    }
  }

  function teardownSocket(tab: TabRuntime): void {
    if (tab.pingTimer) {
      clearInterval(tab.pingTimer);
      tab.pingTimer = null;
    }
    if (tab.ws) {
      try {
        tab.ws.onopen = null;
        tab.ws.onmessage = null;
        tab.ws.onclose = null;
        tab.ws.onerror = null;
        if (tab.ws.readyState === WebSocket.OPEN || tab.ws.readyState === WebSocket.CONNECTING) {
          tab.ws.close(1000, "client close");
        }
      } catch {
        // ignore
      }
      tab.ws = null;
    }
  }

  function connectTab(tab: TabRuntime): void {
    teardownSocket(tab);
    tab.state = "connecting";
    const ws = new WebSocket(buildWsUrl(tab.target.id));
    ws.binaryType = "arraybuffer";
    tab.ws = ws;

    ws.onopen = () => {
      tab.state = "connected";
      sendResize(tab);
      tab.term?.focus();
      tab.pingTimer = setInterval(() => {
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: "ping" }));
        }
      }, 25000);
    };

    ws.onmessage = (ev) => {
      if (!tab.term) return;
      if (ev.data instanceof ArrayBuffer) {
        tab.term.write(new Uint8Array(ev.data));
      } else if (typeof ev.data === "string") {
        // Control messages (pong) are ignored in terminal output
      }
    };

    ws.onerror = () => {
      tab.state = "error";
    };

    ws.onclose = (ev) => {
      if (tab.pingTimer) {
        clearInterval(tab.pingTimer);
        tab.pingTimer = null;
      }
      if (tab.state !== "error") {
        tab.state = "closed";
      }
      tab.term?.writeln(`\r\n\x1b[33m[连接已断开 (code ${ev.code})，点击右上角「重连」恢复]\x1b[0m`);
    };
  }

  function mountTerminalForTab(tab: TabRuntime, el: HTMLDivElement): void {
    if (tab.term) return;
    const term = new Terminal({
      cursorBlink: true,
      cursorStyle: "bar",
      fontFamily: "'JetBrains Mono', 'SF Mono', Menlo, Monaco, Consolas, monospace",
      fontSize,
      lineHeight: 1.25,
      scrollback: 10000,
      theme: xtermTheme,
      allowProposedApi: false,
      rightClickSelectsWord: false,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.loadAddon(new WebLinksAddon());
    term.open(el);
    fit.fit();

    term.attachCustomKeyEventHandler((e: KeyboardEvent) => {
      if (e.type !== "keydown") return true;
      const key = e.key.toLowerCase();
      const ctrlOnly = e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey;
      const metaOnly = e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey;
      const ctrlShift = e.ctrlKey && e.shiftKey && !e.metaKey && !e.altKey;
      const metaShift = e.metaKey && e.shiftKey && !e.ctrlKey && !e.altKey;
      const primaryMod = isMac ? metaOnly : ctrlOnly;

      // Smart Ctrl+C: copy when text is selected, otherwise send SIGINT (^C) to shell
      if (ctrlOnly && key === "c") {
        if (term.hasSelection()) {
          e.preventDefault();
          void copySelectionFromTab(tab, true);
          return false;
        }
        return true;
      }

      // Cmd+C (macOS) or Ctrl/Cmd+Shift+C (universal): copy selection, never open DevTools inspector
      if ((metaOnly && key === "c") || ((ctrlShift || metaShift) && key === "c")) {
        e.preventDefault();
        if (term.hasSelection()) {
          void copySelectionFromTab(tab, false);
        }
        return false;
      }

      // Primary Paste (Ctrl+V on Win/Linux, Cmd+V on macOS):
      // Return false WITHOUT preventDefault so browser triggers native paste event into xterm once (zero double-paste).
      if (primaryMod && key === "v") {
        return false;
      }

      // Ctrl/Cmd+Shift+V: explicit clipboard paste (also prevents browser conflicts)
      if ((ctrlShift || metaShift) && key === "v") {
        e.preventDefault();
        void pasteClipboardToTab(tab);
        return false;
      }

      // Select All: Cmd+A (macOS) or Ctrl+Shift+A (preserves Ctrl+A readline start-of-line)
      if ((metaOnly && key === "a") || (ctrlShift && key === "a")) {
        e.preventDefault();
        term.selectAll();
        return false;
      }

      // Clear Screen: Cmd+K (macOS) or Ctrl+Shift+K (preserves Ctrl+K kill-line & Ctrl+L shell clear)
      if ((metaOnly && key === "k") || (ctrlShift && key === "k")) {
        e.preventDefault();
        term.clear();
        showToast("已清屏");
        return false;
      }

      // In-terminal Search: Ctrl/Cmd+F or Ctrl/Cmd+Shift+F
      if (((primaryMod || ctrlShift || metaShift) && key === "f")) {
        e.preventDefault();
        void openSearchBar();
        return false;
      }

      // Font Zoom: Ctrl/Cmd + '=' / '+' / '-' / '0'
      if (primaryMod && (e.key === "=" || e.key === "+")) {
        e.preventDefault();
        applyFontSize(fontSize + 1);
        return false;
      }
      if (primaryMod && e.key === "-") {
        e.preventDefault();
        applyFontSize(fontSize - 1);
        return false;
      }
      if (primaryMod && e.key === "0") {
        e.preventDefault();
        applyFontSize(DEFAULT_FONT_SIZE);
        return false;
      }

      return true;
    });

    tab.term = term;
    tab.fit = fit;
    tab.containerEl = el;
    tab.cols = term.cols;
    tab.rows = term.rows;

    term.onData((data) => {
      if (tab.ws && tab.ws.readyState === WebSocket.OPEN) {
        tab.ws.send(encoder.encode(data));
      }
    });

    const ro = new ResizeObserver(() => {
      if (visible && activeTabId === tab.id) {
        sendResize(tab);
      }
    });
    ro.observe(el);
    tab.resizeObserver = ro;

    connectTab(tab);
  }

  function terminalHostAction(node: HTMLDivElement, tab: TabRuntime) {
    mountTerminalForTab(tab, node);
    return {
      destroy() {
        tab.resizeObserver?.disconnect();
        tab.resizeObserver = null;
      },
    };
  }

  async function openOrSwitchTarget(target: TerminalTarget): Promise<void> {
    closeContextMenu();
    if (searchOpen) {
      searchMatches = [];
      searchIndex = -1;
    }
    const existing = openTabs.find((t) => t.id === target.id);
    if (existing) {
      activeTabId = existing.id;
      await tick();
      sendResize(existing);
      existing.term?.focus();
      return;
    }
    const tab: TabRuntime = $state({
      id: target.id,
      target,
      state: "connecting",
      cols: 120,
      rows: 32,
      term: null,
      fit: null,
      ws: null,
      pingTimer: null,
      resizeObserver: null,
      containerEl: null,
    });
    openTabs = [...openTabs, tab];
    activeTabId = tab.id;
    await tick();
  }

  function closeTab(id: string): void {
    const idx = openTabs.findIndex((t) => t.id === id);
    if (idx === -1) return;
    const tab = openTabs[idx];
    teardownSocket(tab);
    tab.resizeObserver?.disconnect();
    tab.term?.dispose();
    openTabs = openTabs.filter((t) => t.id !== id);
    if (activeTabId === id) {
      const next = openTabs[Math.min(idx, openTabs.length - 1)] ?? null;
      activeTabId = next ? next.id : null;
      if (next) {
        void tick().then(() => {
          sendResize(next);
          next.term?.focus();
        });
      }
    }
  }

  function closeAllTabs(): void {
    for (const tab of openTabs) {
      teardownSocket(tab);
      tab.resizeObserver?.disconnect();
      tab.term?.dispose();
    }
    openTabs = [];
    activeTabId = null;
  }

  function reconnectActive(): void {
    const tab = openTabs.find((t) => t.id === activeTabId);
    if (!tab) return;
    tab.term?.writeln("\r\n\x1b[36m[正在重新连接...]\x1b[0m");
    connectTab(tab);
  }

  async function resetActiveSession(): Promise<void> {
    const tab = openTabs.find((t) => t.id === activeTabId);
    if (!tab) return;
    resettingTarget = true;
    try {
      teardownSocket(tab);
      await fetch(apiUrl("/api/terminal/session/reset"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ target: tab.target.id }),
      });
      tab.term?.reset();
      tab.term?.writeln("\x1b[36m[已重置 tmux 会话，正在启动新终端...]\x1b[0m");
      connectTab(tab);
    } finally {
      resettingTarget = false;
    }
  }

  $effect(() => {
    if (visible && activeTabId) {
      const tab = openTabs.find((t) => t.id === activeTabId);
      if (tab) {
        void tick().then(() => {
          sendResize(tab);
          tab.term?.focus();
        });
      }
    }
  });

  onMount(() => {
    void fetchStatus();
    const onWindowPointerDown = (e: PointerEvent) => {
      if (!ctxMenu.open) return;
      const target = e.target as HTMLElement | null;
      if (target?.closest("[data-terminal-ctx-menu]")) return;
      closeContextMenu();
    };
    const onWindowKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (ctxMenu.open) {
          closeContextMenu();
          activeTab?.term?.focus();
        } else if (searchOpen) {
          closeSearchBar();
        }
      }
    };
    const onWindowBlur = () => closeContextMenu();
    window.addEventListener("pointerdown", onWindowPointerDown, true);
    window.addEventListener("keydown", onWindowKeyDown);
    window.addEventListener("blur", onWindowBlur);
    return () => {
      window.removeEventListener("pointerdown", onWindowPointerDown, true);
      window.removeEventListener("keydown", onWindowKeyDown);
      window.removeEventListener("blur", onWindowBlur);
    };
  });

  onDestroy(() => {
    if (toastTimer) clearTimeout(toastTimer);
    closeAllTabs();
  });

  let activeTab = $derived(openTabs.find((t) => t.id === activeTabId) ?? null);

  function dotColor(state: ConnState): string {
    if (state === "connected") return "bg-emerald-400";
    if (state === "connecting") return "bg-amber-400 animate-pulse";
    return "bg-rose-500";
  }
</script>

<div class="flex h-full min-h-0 flex-col bg-background">
  {#if loading}
    <div class="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground">
      <Loader2 class="size-4 animate-spin" />
      <span>正在校验 Tailscale 身份与终端状态…</span>
    </div>
  {:else if !status?.enabled}
    <div class="flex flex-1 items-center justify-center p-6">
      <div class="w-full max-w-md rounded-xl border bg-card p-6 text-center shadow-sm">
        <ShieldAlert class="mx-auto mb-3 size-10 text-muted-foreground" />
        <h3 class="text-base font-semibold">集群终端未启用</h3>
        <p class="mt-2 text-sm text-muted-foreground">
          服务端尚未配置 <code class="rounded bg-muted px-1 py-0.5 text-xs">-terminal-auth-file</code> 参数。
        </p>
      </div>
    </div>
  {:else if !status.tailscale_verified}
    <div class="flex flex-1 items-center justify-center p-6">
      <div class="w-full max-w-md rounded-xl border border-amber-500/30 bg-card p-6 shadow-sm">
        <div class="mb-3 flex items-center gap-2.5 text-amber-500">
          <ShieldAlert class="size-6 shrink-0" />
          <h3 class="text-base font-semibold text-foreground">仅限 Tailscale 认证设备访问</h3>
        </div>
        <p class="text-sm leading-relaxed text-muted-foreground">
          为确保集群安全，网页终端仅允许通过 <strong>本人或已分享的 Tailscale</strong> 接入
          <code class="rounded bg-muted px-1 py-0.5 text-xs">https://gateway.example-tailnet.ts.net</code>
          访问，已自动拦截非 Tailscale 来源请求。
        </p>
        <div class="mt-4 flex justify-end">
          <button
            type="button"
            onclick={() => void fetchStatus()}
            class="inline-flex h-9 items-center gap-1.5 rounded-md border bg-background px-3 text-xs font-medium hover:bg-muted"
          >
            <RefreshCw class="size-3.5" />
            重新检测
          </button>
        </div>
      </div>
    </div>
  {:else if !status.password_configured}
    <div class="flex flex-1 items-center justify-center p-6">
      <div class="w-full max-w-md rounded-xl border bg-card p-6 shadow-sm">
        <div class="mb-4 flex items-center gap-2.5">
          <div class="flex size-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
            <KeyRound class="size-5" />
          </div>
          <div class="min-w-0">
            <h3 class="text-base font-semibold">首次使用 · 初始化终端解锁密码</h3>
            <p class="truncate text-xs text-muted-foreground">
              Tailscale 已验证：{status.user?.display_name}（{status.user?.login}）
            </p>
          </div>
        </div>

        {#if status.user?.is_owner}
          <form id="terminal-setup-form" onsubmit={handleSetup} class="space-y-4">
            <input
              type="text"
              name="username"
              autocomplete="username"
              value={status.user?.login ?? ""}
              readonly
              tabindex="-1"
              class="sr-only"
              aria-hidden="true"
            />
            <div class="space-y-1.5">
              <label for="terminal-new-password" class="block text-xs font-medium text-foreground">
                设置终端解锁密码（至少 8 位）
              </label>
              <div class="relative">
                <input
                  id="terminal-new-password"
                  name="password"
                  type={showPassword ? "text" : "password"}
                  autocomplete="new-password"
                  minlength="8"
                  maxlength="256"
                  required
                  enterkeyhint="done"
                  bind:value={passwordInput}
                  placeholder="请输入强密码（支持粘贴与密码管理器）"
                  class="flex h-10 w-full rounded-md border bg-background px-3 pr-10 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                />
                <button
                  type="button"
                  onclick={() => (showPassword = !showPassword)}
                  aria-label={showPassword ? "隐藏密码" : "显示密码"}
                  class="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-muted-foreground hover:text-foreground"
                >
                  {#if showPassword}
                    <EyeOff class="size-4" />
                  {:else}
                    <Eye class="size-4" />
                  {/if}
                </button>
              </div>
              <p class="text-[11px] text-muted-foreground">
                密码采用 scrypt 加盐哈希仅存于主机本地（权限 0600）。设置后，你本人及已分享 Tailscale 的成员均需凭此密码解锁。
              </p>
            </div>

            {#if errorMsg}
              <div role="alert" class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                {errorMsg}
              </div>
            {/if}

            <button
              type="submit"
              disabled={submitting || passwordInput.length < 8}
              class="inline-flex h-10 w-full items-center justify-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
            >
              {#if submitting}
                <Loader2 class="size-4 animate-spin" />
              {:else}
                <ShieldCheck class="size-4" />
              {/if}
              设置密码并解锁终端
            </button>
          </form>
        {:else}
          <div class="rounded-md border bg-muted/40 p-3.5 text-sm text-muted-foreground">
            管理员尚未完成终端密码初始化，请联系 Tailscale 节点管理员首次登录并设置密码后再使用。
          </div>
        {/if}
      </div>
    </div>
  {:else if !status.unlocked}
    <div class="flex flex-1 items-center justify-center p-6">
      <div class="w-full max-w-md rounded-xl border bg-card p-6 shadow-sm">
        <div class="mb-4 flex items-center gap-2.5">
          <div class="flex size-10 items-center justify-center rounded-lg bg-emerald-500/10 text-emerald-500">
            <ShieldCheck class="size-5" />
          </div>
          <div class="min-w-0 flex-1">
            <h3 class="text-base font-semibold">集群终端已锁定</h3>
            <p class="truncate text-xs text-muted-foreground">
              {status.user?.display_name} · {status.user?.node_name}
              <span class="ml-1 rounded border px-1 py-0.5 text-[10px]">
                {status.user?.is_owner ? "管理员" : "已分享设备"}
              </span>
            </p>
          </div>
        </div>

        <form id="terminal-unlock-form" onsubmit={handleUnlock} class="space-y-4">
          <input
            type="text"
            name="username"
            autocomplete="username"
            value={status.user?.login ?? ""}
            readonly
            tabindex="-1"
            class="sr-only"
            aria-hidden="true"
          />
          <div class="space-y-1.5">
            <label for="terminal-current-password" class="block text-xs font-medium text-foreground">
              终端解锁密码
            </label>
            <div class="relative">
              <input
                id="terminal-current-password"
                name="password"
                type={showPassword ? "text" : "password"}
                autocomplete="current-password"
                required
                enterkeyhint="done"
                bind:value={passwordInput}
                placeholder="请输入终端解锁密码"
                class="flex h-10 w-full rounded-md border bg-background px-3 pr-10 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              />
              <button
                type="button"
                onclick={() => (showPassword = !showPassword)}
                aria-label={showPassword ? "隐藏密码" : "显示密码"}
                class="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-muted-foreground hover:text-foreground"
              >
                {#if showPassword}
                  <EyeOff class="size-4" />
                {:else}
                  <Eye class="size-4" />
                {/if}
              </button>
            </div>
          </div>

          {#if errorMsg}
            <div role="alert" class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
              {errorMsg}
            </div>
          {/if}

          <button
            type="submit"
            disabled={submitting || !passwordInput}
            class="inline-flex h-10 w-full items-center justify-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
          >
            {#if submitting}
              <Loader2 class="size-4 animate-spin" />
            {:else}
              <TerminalIcon class="size-4" />
            {/if}
            解锁集群终端
          </button>
        </form>
      </div>
    </div>
  {:else}
    <!-- Unlocked Multi-Node Terminal Workspace -->
    <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b bg-muted/30 px-2.5 py-1.5">
      <!-- Mode switcher: Terminal vs Multi-User MCP Governance -->
      <div class="inline-flex items-center rounded-md border bg-background p-0.5 text-xs">
        <button
          type="button"
          onclick={() => (viewMode = "terminal")}
          class="inline-flex h-6 items-center gap-1 rounded px-2 font-medium transition-colors {viewMode === 'terminal'
            ? 'bg-primary text-primary-foreground'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          <TerminalIcon class="size-3" />
          终端
        </button>
        <button
          type="button"
          onclick={() => (viewMode = "mcp")}
          class="inline-flex h-6 items-center gap-1 rounded px-2 font-medium transition-colors {viewMode === 'mcp'
            ? 'bg-primary text-primary-foreground'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          <SlidersHorizontal class="size-3" />
          MCP 授权
        </button>
      </div>

      <!-- Quick-open target buttons -->
      {#if viewMode === "terminal"}
      <div class="flex flex-wrap items-center gap-1">
        {#each status.targets ?? [] as target (target.id)}
          {@const tab = openTabs.find((t) => t.id === target.id)}
          {@const isActive = activeTabId === target.id}
          <div
            class="inline-flex items-center rounded-md border text-xs transition-colors {isActive
              ? 'border-primary/50 bg-primary/15 text-foreground font-medium'
              : tab
                ? 'border-border bg-background text-foreground hover:bg-muted'
                : 'border-dashed border-border/70 bg-transparent text-muted-foreground hover:bg-muted hover:text-foreground'}"
          >
            <button
              type="button"
              onclick={() => void openOrSwitchTarget(target)}
              title={target.description}
              class="inline-flex h-7 items-center gap-1.5 px-2.5"
            >
              {#if tab}
                <span class={`size-1.5 rounded-full ${dotColor(tab.state)}`}></span>
              {:else}
                <TerminalIcon class="size-3 opacity-60" />
              {/if}
              <span>{target.label}</span>
            </button>
            {#if tab}
              <button
                type="button"
                onclick={() => closeTab(target.id)}
                title="关闭此标签（tmux 模式下后台任务仍保留）"
                aria-label={`关闭 ${target.label}`}
                class="mr-1 rounded p-0.5 text-muted-foreground hover:bg-muted hover:text-foreground"
              >
                <X class="size-3" />
              </button>
            {/if}
          </div>
        {/each}
      </div>
      {/if}

      <!-- Right action bar -->
      <div class="ml-auto flex items-center gap-1.5">
        {#if viewMode === "terminal" && status.tmux_available}
          <label
            class="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border bg-background px-2 text-xs text-muted-foreground select-none"
            title="开启后通过主机 tmux 保持会话，刷新或切换页面不会中断正在执行的命令"
          >
            <input type="checkbox" bind:checked={persistTmux} class="size-3.5 accent-primary" />
            <span class="hidden md:inline">tmux 保持</span>
          </label>
        {/if}

        {#if viewMode === "terminal" && activeTab}
          <button
            type="button"
            onclick={() => void openSearchBar()}
            title={`在终端输出中搜索（${isMac ? "Cmd+F" : "Ctrl+F"}）`}
            class="inline-flex h-7 items-center gap-1 rounded-md border bg-background px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground {searchOpen ? 'border-primary/50 text-foreground' : ''}"
          >
            <Search class="size-3.5" />
            <span class="hidden xl:inline">搜索</span>
          </button>
          <button
            type="button"
            onclick={clearActiveTerminal}
            title={`清空屏幕（${isMac ? "Cmd+K" : "Ctrl+Shift+K"}）`}
            class="inline-flex h-7 items-center gap-1 rounded-md border bg-background px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground"
          >
            <Eraser class="size-3.5" />
            <span class="hidden xl:inline">清屏</span>
          </button>
          <div class="hidden items-center rounded-md border bg-background sm:inline-flex" title="调整终端字号（Ctrl/Cmd + / - / 0）">
            <button
              type="button"
              onclick={() => applyFontSize(fontSize - 1)}
              disabled={fontSize <= MIN_FONT_SIZE}
              aria-label="缩小字号"
              class="inline-flex h-7 w-6 items-center justify-center text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
            >
              <Minus class="size-3" />
            </button>
            <button
              type="button"
              onclick={() => applyFontSize(DEFAULT_FONT_SIZE)}
              title="点击重置默认字号"
              class="h-7 px-1 font-mono text-[11px] tabular-nums text-muted-foreground hover:text-foreground"
            >
              {fontSize}
            </button>
            <button
              type="button"
              onclick={() => applyFontSize(fontSize + 1)}
              disabled={fontSize >= MAX_FONT_SIZE}
              aria-label="放大字号"
              class="inline-flex h-7 w-6 items-center justify-center text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
            >
              <Plus class="size-3" />
            </button>
          </div>
          <button
            type="button"
            onclick={reconnectActive}
            title="重新连接当前节点终端"
            class="inline-flex h-7 items-center gap-1 rounded-md border bg-background px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground"
          >
            <RefreshCw class="size-3.5" />
            <span class="hidden sm:inline">重连</span>
          </button>
          <button
            type="button"
            onclick={() => void resetActiveSession()}
            disabled={resettingTarget}
            title="结束当前节点后台 tmux 会话并重启全新终端"
            class="inline-flex h-7 items-center gap-1 rounded-md border bg-background px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50"
          >
            <RotateCcw class="size-3.5 {resettingTarget ? 'animate-spin' : ''}" />
            <span class="hidden sm:inline">重置会话</span>
          </button>
        {/if}

        {#if status.user?.is_owner}
          <button
            type="button"
            onclick={openChangePasswordDialog}
            title="修改终端解锁密码"
            class="inline-flex h-7 items-center gap-1 rounded-md border bg-background px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground"
          >
            <KeyRound class="size-3.5" />
            <span class="hidden lg:inline">改密</span>
          </button>
        {/if}

        <button
          type="button"
          onclick={() => void handleLock()}
          title="立即锁定终端并断开全部会话"
          class="inline-flex h-7 items-center gap-1 rounded-md border border-destructive/40 bg-destructive/10 px-2 text-xs text-destructive hover:bg-destructive/20"
        >
          <Lock class="size-3.5" />
          <span class="hidden sm:inline">锁定</span>
        </button>
      </div>
    </div>

    <!-- Terminal Canvas Area (kept mounted when switching to MCP panel so active SSH stays alive!) -->
    <div class="relative min-h-0 flex-1 bg-[#0b0e14]" class:hidden={viewMode !== "terminal"}>
      {#if openTabs.length === 0}
        <div class="flex h-full flex-col items-center justify-center gap-2 text-sm text-slate-400">
          <TerminalIcon class="size-8 opacity-50" />
          <span>点击上方节点按钮打开终端会话</span>
        </div>
      {:else}
        {#each openTabs as tab (tab.id)}
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="h-full w-full p-2"
            class:hidden={activeTabId !== tab.id}
            use:terminalHostAction={tab}
            oncontextmenu={(e) => openContextMenu(e, tab)}
            onauxclick={(e) => {
              if (e.button === 1) {
                e.preventDefault();
                void pasteClipboardToTab(tab);
              }
            }}
          ></div>
        {/each}
      {/if}

      <!-- Floating In-Terminal Search Bar -->
      {#if searchOpen && activeTab}
        <div
          class="absolute right-4 top-3 z-30 flex items-center gap-1 rounded-lg border border-slate-700/90 bg-[#141923]/95 px-2 py-1.5 text-xs text-slate-100 shadow-xl backdrop-blur"
        >
          <Search class="size-3.5 shrink-0 text-slate-400" />
          <input
            bind:this={searchInputEl}
            type="text"
            bind:value={searchQuery}
            oninput={() => runTerminalSearch(-1)}
            onkeydown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                stepTerminalSearch(e.shiftKey ? -1 : 1);
              } else if (e.key === "Escape") {
                e.preventDefault();
                closeSearchBar();
              }
            }}
            placeholder="搜索终端输出..."
            class="w-44 bg-transparent text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none sm:w-56"
          />
          <button
            type="button"
            onclick={() => {
              searchCaseSensitive = !searchCaseSensitive;
              runTerminalSearch(-1);
            }}
            title="区分大小写"
            class="rounded px-1.5 py-0.5 font-mono text-[11px] transition-colors {searchCaseSensitive
              ? 'bg-primary text-primary-foreground'
              : 'text-slate-400 hover:bg-slate-800 hover:text-slate-100'}"
          >
            Aa
          </button>
          <span class="min-w-[3.5rem] text-center font-mono text-[11px] tabular-nums text-slate-400">
            {#if !searchQuery}
              —
            {:else if searchMatches.length === 0}
              0/0
            {:else}
              {searchIndex + 1}/{searchMatches.length}
            {/if}
          </span>
          <button
            type="button"
            onclick={() => stepTerminalSearch(-1)}
            disabled={searchMatches.length === 0}
            title="上一处（Shift+Enter）"
            aria-label="上一处"
            class="rounded p-1 text-slate-300 hover:bg-slate-800 disabled:opacity-35"
          >
            <ArrowUp class="size-3.5" />
          </button>
          <button
            type="button"
            onclick={() => stepTerminalSearch(1)}
            disabled={searchMatches.length === 0}
            title="下一处（Enter）"
            aria-label="下一处"
            class="rounded p-1 text-slate-300 hover:bg-slate-800 disabled:opacity-35"
          >
            <ArrowDown class="size-3.5" />
          </button>
          <button
            type="button"
            onclick={closeSearchBar}
            title="关闭搜索（Esc）"
            aria-label="关闭搜索"
            class="rounded p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-100"
          >
            <X class="size-3.5" />
          </button>
        </div>
      {/if}

      <!-- Subtle Transient Feedback Toast -->
      {#if toastText}
        <div
          role="status"
          class="pointer-events-none absolute bottom-3 right-4 z-30 inline-flex items-center gap-1.5 rounded-md border border-slate-700/80 bg-[#141923]/95 px-2.5 py-1 text-xs text-slate-200 shadow-lg backdrop-blur"
        >
          <Check class="size-3.5 text-emerald-400" />
          <span>{toastText}</span>
        </div>
      {/if}
    </div>

    <!-- Custom Terminal Right-Click Context Menu -->
    {#if ctxMenu.open && activeTab}
      <div
        data-terminal-ctx-menu
        role="menu"
        style={`left: ${ctxMenu.x}px; top: ${ctxMenu.y}px;`}
        class="fixed z-50 w-54 rounded-lg border border-slate-700/90 bg-[#141923]/98 p-1 text-xs text-slate-200 shadow-2xl backdrop-blur select-none"
      >
        <button
          type="button"
          role="menuitem"
          disabled={!ctxMenu.hasSelection}
          onclick={() => {
            closeContextMenu();
            void copySelectionFromTab(activeTab, false);
            activeTab?.term?.focus();
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800 disabled:opacity-40 disabled:hover:bg-transparent"
        >
          <span class="inline-flex items-center gap-2"><Copy class="size-3.5 text-slate-400" />复制</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+C" : "Ctrl+C"}</span>
        </button>
        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            void pasteClipboardToTab(activeTab);
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="inline-flex items-center gap-2"><ClipboardPaste class="size-3.5 text-slate-400" />粘贴</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+V" : "Ctrl+V"}</span>
        </button>
        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            activeTab?.term?.selectAll();
            activeTab?.term?.focus();
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="pl-5.5">全选缓冲区</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+A" : "Ctrl+Shift+A"}</span>
        </button>

        <div class="my-1 border-t border-slate-800"></div>

        <button
          type="button"
          role="menuitem"
          onclick={() => void openSearchBar()}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="inline-flex items-center gap-2"><Search class="size-3.5 text-slate-400" />终端内搜索</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+F" : "Ctrl+F"}</span>
        </button>
        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            clearActiveTerminal();
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="inline-flex items-center gap-2"><Eraser class="size-3.5 text-slate-400" />清空屏幕</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+K" : "Ctrl+Shift+K"}</span>
        </button>
        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            activeTab?.term?.scrollToBottom();
            activeTab?.term?.focus();
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="pl-5.5">滚动到底部</span>
        </button>

        <div class="my-1 border-t border-slate-800"></div>

        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            applyFontSize(fontSize + 1);
            activeTab?.term?.focus();
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="inline-flex items-center gap-2"><Plus class="size-3.5 text-slate-400" />放大字号</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+=" : "Ctrl+="}</span>
        </button>
        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            applyFontSize(fontSize - 1);
            activeTab?.term?.focus();
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-slate-800"
        >
          <span class="inline-flex items-center gap-2"><Minus class="size-3.5 text-slate-400" />缩小字号</span>
          <span class="font-mono text-[10px] text-slate-500">{isMac ? "Cmd+-" : "Ctrl+-"}</span>
        </button>

        <div class="my-1 border-t border-slate-800"></div>

        <button
          type="button"
          role="menuitem"
          onclick={() => {
            closeContextMenu();
            sendRawToActive("\x03");
          }}
          class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left text-amber-300 hover:bg-slate-800"
        >
          <span class="pl-5.5">发送中断信号</span>
          <span class="font-mono text-[10px] text-slate-500">^C</span>
        </button>
      </div>
    {/if}

    {#if viewMode === "mcp"}
      <div class="min-h-0 flex-1 overflow-hidden">
        <ClusterMcpPanel />
      </div>
    {/if}

    <!-- Compact Footer Status Bar -->
    <div class="flex shrink-0 items-center justify-between gap-2 border-t bg-muted/30 px-3 py-1 text-[11px] text-muted-foreground">
      <div class="flex min-w-0 items-center gap-2 truncate">
        <ShieldCheck class="size-3.5 shrink-0 text-emerald-500" />
        <span class="truncate">
          Tailscale: {status.user?.login}（{status.user?.node_name}）
        </span>
        {#if activeTab}
          <span class="hidden sm:inline">·</span>
          <span class="hidden truncate sm:inline">{activeTab.target.description}</span>
        {/if}
      </div>
      <div class="flex shrink-0 items-center gap-3 font-mono tabular-nums">
        {#if activeTab}
          <span>{activeTab.cols}×{activeTab.rows}</span>
        {/if}
        <span class="hidden md:inline font-sans">
          选中时 Ctrl+C 复制 · {isMac ? "Cmd+C/V" : "Ctrl+V"} 复制粘贴 · 右键菜单 · {isMac ? "Cmd+F" : "Ctrl+F"} 搜索
        </span>
      </div>
    </div>
  {/if}
</div>

<!-- Native Dialog for Owner Password Change -->
<dialog
  bind:this={changeDialogEl}
  class="m-auto w-full max-w-md rounded-xl border bg-card p-0 text-card-foreground shadow-lg backdrop:bg-black/60"
>
  <form onsubmit={handleChangePassword} class="space-y-4 p-6">
    <div class="flex items-center justify-between">
      <h3 class="text-base font-semibold">修改终端解锁密码</h3>
      <button
        type="button"
        onclick={closeChangePasswordDialog}
        aria-label="关闭"
        class="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
      >
        <X class="size-4" />
      </button>
    </div>

    <input
      type="text"
      name="username"
      autocomplete="username"
      value={status?.user?.login ?? ""}
      readonly
      tabindex="-1"
      class="sr-only"
      aria-hidden="true"
    />

    <div class="space-y-1.5">
      <label for="change-current-pwd" class="block text-xs font-medium">当前密码</label>
      <input
        id="change-current-pwd"
        name="current-password"
        type={showChangePwd ? "text" : "password"}
        autocomplete="current-password"
        required
        enterkeyhint="next"
        bind:value={currentPwdInput}
        class="flex h-9 w-full rounded-md border bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      />
    </div>

    <div class="space-y-1.5">
      <label for="change-new-pwd" class="block text-xs font-medium">新密码（至少 8 位）</label>
      <input
        id="change-new-pwd"
        name="new-password"
        type={showChangePwd ? "text" : "password"}
        autocomplete="new-password"
        minlength="8"
        maxlength="256"
        required
        enterkeyhint="done"
        bind:value={newPwdInput}
        class="flex h-9 w-full rounded-md border bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      />
    </div>

    <label class="inline-flex cursor-pointer items-center gap-2 text-xs text-muted-foreground select-none">
      <input type="checkbox" bind:checked={showChangePwd} class="size-3.5 accent-primary" />
      显示密码明文
    </label>

    {#if changePwdError}
      <div role="alert" class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
        {changePwdError}
      </div>
    {/if}
    {#if changePwdSuccess}
      <div role="status" class="rounded-md border border-emerald-500/40 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-500">
        {changePwdSuccess}
      </div>
    {/if}

    <div class="flex justify-end gap-2 pt-1">
      <button
        type="button"
        onclick={closeChangePasswordDialog}
        class="inline-flex h-9 items-center rounded-md border bg-background px-3 text-xs font-medium hover:bg-muted"
      >
        取消
      </button>
      <button
        type="submit"
        disabled={changingPwd || !currentPwdInput || newPwdInput.length < 8}
        class="inline-flex h-9 items-center gap-1.5 rounded-md bg-primary px-4 text-xs font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
      >
        {#if changingPwd}
          <Loader2 class="size-3.5 animate-spin" />
        {/if}
        更新密码
      </button>
    </div>
  </form>
</dialog>
