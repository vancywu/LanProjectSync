import { test, expect } from "@playwright/test";

// Smoke coverage for the Fluent/React shell. The Wails bridge is replaced with a
// deterministic stub before the app boots, so these tests exercise routing,
// rendering and dialogs without a Go backend.

const state = {
  id: "self-1", name: "工作机", mappings: {}, projects: [{ id: "p1", name: "LanProjectSync", path: "D:\\code\\LanProjectSync", excludes: [] }],
  devices: [
    { id: "d1", name: "书房主机", address: "192.168.1.20:47831", connected: true, favorite: true, seen: Date.now() / 1000 - 2, verified: true },
    { id: "d2", name: "客厅笔记本", address: "192.168.1.31:47831", connected: false, favorite: false, seen: Date.now() / 1000 - 60, verified: true },
  ],
  connections: [], peer: { id: "d1", name: "书房主机", projects: [{ id: "r1", name: "LanProjectSync", excludes: [], file_write: true }] },
  pairing: null, busy: false, receiving: false, message: "准备就绪", error: "",
  progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 }, preview: null,
  jobs: [], retries: [], resumes: [], conflicts: [], backups: [], snapshot: [], snapshot_available: true,
  snapshot_storage: { used: 0, allocated: 0, max: 0, volumes: 0, checked: 0 },
  file_transfer: { active: false, op: "", current: "", done: 0, total: 0, bytes: 0, file_done: 0, file_total: 0, speed: 0, remaining: 0 },
  auto_sync: [], parallel: 32, backup_enabled: true, full_check: false, code: "ABCD-EFGH", fingerprint: "AA:BB", port: 47831,
  logs: [], version: "0.10.9", sync_authorizations: [],
  terminal: { supported: true, requests: [], grants: [], sessions: [] },
  update: null, frontend_version: "0.10.9", frontend_reload_required: false, frontend_update: null,
  network_auth: { enabled: false, mode: "wifi", ssid: "", url: "", username: "", service: "", user_selector: "", password_selector: "", submit_selector: "", has_password: false, result: { state: "", message: "", checked: 0 }, schedule: "off" },
  active_job: null,
};

const assistant = {
  revision: 3, configured: true,
  config: { mode: "web", endpoint: "https://api.deepseek.com", model: "deepseek-chat", root: "D:\\code\\LanProjectSync", max_steps: 12, context_tokens: 48000, temperature: 0.2, approval_mode: "ask", allow_network: false, allow_dangerous: false, command_timeout: 60, max_output: 24000, max_tokens: 4096, system_prompt: "", web_min_delay_seconds: 3, web_max_delay_seconds: 10, web_hourly_limit: 60, web_daily_limit: 300, web_auto_handoff_turns: 30, web_file_upload: true, web_long_output_runes: 2000, has_key: false, key_hint: "" },
  conversations: [{ id: "c1", workspace_id: "w1", title: "检查项目结构", created: 0, updated: Date.now() / 1000 - 60, message_count: 2 }],
  active_id: "c1", workspaces: [{ id: "w1", name: "LanProjectSync", path: "D:\\code\\LanProjectSync", created: 0, updated: 0 }],
  active_workspace: "w1", run: { running: false, phase: "", step: 0, max_steps: 12 },
  usage: { input_tokens: 0, output_tokens: 0, context_used: 0, context_budget: 48000, message_count: 2, compacted: 0 },
  roots: [], skills: [], tools: [],
  web: { running: true, ready: true, login_required: false, browser: "Chrome", message: "网页版已就绪" },
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(({ fake, ass }) => {
    const listing = (path = "") => ({
      path, parent: "", read_only: false, truncated: false,
      entries: [
        { name: "docs", path: (path ? path + "\\" : "") + "docs", dir: true, link: false, size: 0, modified: Date.now() / 1000, mode: "drwx" },
        { name: "README.md", path: (path ? path + "\\" : "") + "README.md", dir: false, link: false, size: 4821, modified: Date.now() / 1000, mode: "-rw" },
      ],
    });
    window.go = { main: { App: {
      State: async () => fake,
      Action: async () => {},
      Logs: async () => ["[info] 应用已启动"],
      FileRoots: async () => [{ id: "p1", name: "LanProjectSync", path: "D:\\code\\LanProjectSync", kind: "project", writable: true }],
      LocalFiles: async (path) => listing(path),
      RemoteFiles: async (_project, path) => listing(path),
      Terminal: async (_host, command) => {
        if (command.op === "request" || command.op === "permission") return { state: "approved", offset: 0, exit: 0 };
        if (command.op === "create") return { id: "sess-1", name: "PowerShell", state: "running", offset: 0, exit: 0, cols: 100, rows: 30 };
        if (command.op === "poll") return { state: "running", offset: command.offset, exit: 0 };
        return { sessions: [], offset: 0, exit: 0 };
      },
      AssistantState: async () => ass,
      AssistantConversation: async () => ({ id: "c1", workspace_id: "w1", title: "检查项目结构", created: 0, updated: 0, messages: [
        { id: "m1", role: "user", content: "帮我梳理项目结构", created: Date.now() / 1000 - 60 },
        { id: "m2", role: "assistant", content: "建议先读 **README.md** 和 wails.json。", created: Date.now() / 1000 - 30 },
      ] }),
      AssistantWebStatus: async () => ass.web,
      AssistantWebOpen: async () => ass.web,
      AssistantSend: async () => ass,
      AssistantStop: async () => {},
      AssistantApprove: async () => {},
      AssistantNew: async () => ass,
      AssistantSelect: async () => ass,
      AssistantDelete: async () => ass,
      AssistantWorkspaceCreate: async () => ass,
      AssistantWorkspaceSelect: async () => ass,
      AssistantSaveConfig: async () => ass,
      AssistantTest: async () => ({ ok: true, model: "deepseek-chat", latency_ms: 12 }),
      PreviewFiles: async (id, page) => ({ page, total: 0, all: 0, counts: { new: 0, overwrite: 0, delete: 0 }, dirs: [], rows: [] }),
      PingHost: async () => 3,
      HostMetrics: async () => ({ time: Date.now(), host: { name: "书房主机", os: "windows", platform: "Windows 11", version: "26200", kernel: "", arch: "amd64", uptime: 10, boot_time: 0, timezone: "Asia/Shanghai", offset: 8, cpu_model: "", cores: 8, threads: 16, mhz: 3200, memory: 1 }, cpu: { percent: 10, per_core: [], user: 0, system: 0, idle: 0, model: "", cores: 8, threads: 16, mhz: 3200 }, memory: { total: 1, used: 0, free: 0, available: 0, cached: 0, percent: 20, swap_total: 0, swap_used: 0, swap_percent: 0 }, network: { upload_rate: 0, download_rate: 0, sent: 0, recv: 0, interfaces: [] }, disks: [], processes: [] }),
    } } };
    window.runtime = { EventsOn: () => () => {}, ClipboardGetText: async () => "", ClipboardSetText: async () => true, WindowMinimise: () => { (window as any).__minimised = true; }, WindowToggleMaximise: () => {}, WindowIsMaximised: async () => false, Quit: () => {} };
  }, { fake: state, ass: assistant });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "主机总览" })).toBeVisible();
});

test("主机总览显示已连接设备", async ({ page }) => {
  await expect(page.getByText("在线设备")).toBeVisible();
  await expect(page.getByText("书房主机").first()).toBeVisible();
});

test("文件页并排显示本机与对端", async ({ page }) => {
  await page.getByRole("button", { name: "文件" }).first().click();
  await expect(page.getByText("本机").first()).toBeVisible();
  await expect(page.getByText("对端").first()).toBeVisible();
  await expect(page.getByText("README.md").first()).toBeVisible();
});

test("终端页空状态可打开新建终端对话框", async ({ page }) => {
  await page.getByRole("button", { name: "终端" }).first().click();
  await expect(page.getByText("终端工作区")).toBeVisible();
  await expect(page.getByLabel("终端列表")).toBeVisible();
  await expect(page.getByText("本机托管终端", { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "新建终端" }).last().click();
  await expect(page.getByRole("dialog").getByText("设备")).toBeVisible();
});

test("助手页渲染对话与网页版状态", async ({ page }) => {
  await page.getByRole("button", { name: "助手" }).first().click();
  await expect(page.getByText("LanProjectSync").first()).toBeVisible();
  await expect(page.getByText("网页版已登录").first()).toBeVisible();
  await expect(page.getByText("建议先读").first()).toBeVisible();
});

test("设置页包含终端外观", async ({ page }) => {
  await page.getByRole("button", { name: "设置" }).first().click();
  await expect(page.getByText("终端", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("字体")).toBeVisible();
  await expect(page.getByText("光标闪烁")).toBeVisible();
});
test("状态栏可打开托管终端", async ({ page }) => {
  await page.getByRole("button", { name: /托管终端/ }).last().click();
  await expect(page.getByRole("dialog").getByText("访问申请", { exact: false })).toBeVisible();
  await expect(page.getByText("当前没有托管会话")).toBeVisible();
});
test("1024 窗口下侧栏不越界且页面无横向滚动", async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 800 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "主机总览" })).toBeVisible();
  const overflow = await page.evaluate(() => {
    const nav = document.querySelector('nav[aria-label="主导航"]');
    if (!nav) return { nav: true, page: false, inside: false };
    const navBox = nav.getBoundingClientRect();
    const inside = [...nav.querySelectorAll("button")].every((button) => button.getBoundingClientRect().right <= navBox.right + 0.5);
    return { nav: nav.scrollWidth > nav.clientWidth, page: document.documentElement.scrollWidth > window.innerWidth, inside };
  });
  expect(overflow).toEqual({ nav: false, page: false, inside: true });
});
test("设置页在空数组为 null 时仍可渲染", async ({ page }) => {
  await page.evaluate(async () => {
    const app = (window as any).go?.main?.App;
    if (!app) return;
    const current = await app.State();
    current.projects = null;
    current.sync_authorizations = null;
    current.logs = null;
    app.State = async () => current;
  });
  await page.waitForTimeout(2200);
  await page.getByRole("button", { name: "设置" }).first().click();
  await expect(page.getByText("设置", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("设备名称")).toBeVisible();
  await expect(page.getByText("本机证书指纹")).toBeVisible();
});
test("无边框窗口控制按钮可用", async ({ page }) => {
  await expect(page.getByRole("button", { name: "最小化" })).toBeVisible();
  await expect(page.getByRole("button", { name: "最大化" })).toBeVisible();
  await expect(page.getByRole("button", { name: "关闭" })).toBeVisible();
  await page.getByRole("button", { name: "最小化" }).click();
  expect(await page.evaluate(() => (window as any).__minimised)).toBe(true);
});
