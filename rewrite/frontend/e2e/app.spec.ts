import { test, expect } from "@playwright/test";
import type { AssistantView } from "../src/api";

// End-to-end smoke suite for the device-centric Fluent/React UI. The Wails
// bridge is replaced with a deterministic stub before the app boots, so these
// tests exercise routing, device workspace context, command palette, rendering,
// and dialogs without a Go backend.

const state = {
  id: "self-1", name: "工作机", mappings: {}, projects: [{ id: "p1", name: "LanProjectSync", path: "D:\\code\\LanProjectSync", excludes: [] }],
  devices: [
    { id: "d1", name: "书房主机", address: "192.168.1.20:47831", connected: true, favorite: true, seen: Date.now() / 1000 - 2, verified: true },
    { id: "d2", name: "客厅笔记本", address: "192.168.1.31:47831", connected: false, favorite: false, seen: Date.now() / 1000 - 60, verified: true },
  ],
  connections: [], peer: { id: "d1", name: "书房主机", projects: [{ id: "r1", name: "LanProjectSync", excludes: [], file_write: true }] },
  pairing: null, busy: false, receiving: false, message: "准备就绪", error: "",
  progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 }, preview: null,
  jobs: [], retries: [], resumes: [], conflicts: [], backups: [], transfer_result: null, acl_repair: null,
  file_transfer: { active: false, op: "", current: "", done: 0, total: 0, bytes: 0, file_done: 0, file_total: 0, speed: 0, remaining: 0 },
  auto_sync: [], parallel: 32, backup_enabled: true, full_check: false, resume_enabled: false, code: "ABCD-EFGH", fingerprint: "AA:BB", port: 47831,
  logs: [], version: "0.13.2", sync_authorizations: [],
  terminal: { supported: true, requests: [], grants: [], sessions: [] },
  update: {
    current_version: "0.13.2", latest_version: "0.13.2", source: "", source_name: "", gitee_version: "", gitee_sequence: 0,
    gitee_available: false, downgrade: false, available: false, status: "ready", error: "", notes: "", progress: 0, total: 0,
    downloaded: false, can_install: false, has_key: false, last_checked: 0, preferences: { auto_check: true, auto_download: false },
  },
  update_notice: null,
  netbird: { management_url: "", device_name: "", has_identity: false, active: false, busy: false, management_connected: false, signal_connected: false, ip: "", status: "未启动", error: "", peers: [], updated: 0 },
  active_job: null,
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(({ fake }) => {
    const listing = (path = "") => ({
      path, parent: "", read_only: false, truncated: false,
      entries: [
        { name: "docs", path: (path ? path + "\\" : "") + "docs", dir: true, link: false, size: 0, modified: Date.now() / 1000, mode: "drwx" },
        { name: "README.md", path: (path ? path + "\\" : "") + "README.md", dir: false, link: false, size: 4821, modified: Date.now() / 1000, mode: "-rw" },
      ],
    });
    (window as any).__transferCalls = [];
    window.go = { main: { App: {
      State: async () => fake,
      Action: async () => {},
      Logs: async () => ["[info] 应用已启动"],
      FileRoots: async () => [{ id: "p1", name: "LanProjectSync", path: "D:\\code\\LanProjectSync", kind: "project", writable: true }],
      LocalFiles: async (path) => listing(path),
      RemoteFiles: async (_project, path) => ({ ...listing(path), entries: [] }),
      UploadFile: async (_project, remotePath, localPath) => { (window as any).__transferCalls.push(["file", remotePath, localPath]); },
      TransferFolder: async (request) => {
        (window as any).__transferCalls.push(["directory", request.remote, request.local]);
        return { completed: request.completed };
      },
      ShellFileIcon: async () => "",
      Terminal: async (_host, command) => {
        if (command.op === "request" || command.op === "permission") return { state: "approved", offset: 0, exit: 0 };
        if (command.op === "create") return { id: "sess-1", name: "PowerShell", state: "running", offset: 0, exit: 0, cols: 100, rows: 30 };
        if (command.op === "poll") return { state: "running", offset: command.offset, exit: 0 };
        return { sessions: [], offset: 0, exit: 0 };
      },
      PreviewFiles: async (id, page) => ({ page, total: 0, all: 0, counts: { new: 0, overwrite: 0, delete: 0 }, dirs: [], rows: [] }),
      PingHost: async () => 3,
      HostMetrics: async () => ({ time: Date.now(), host: { name: "书房主机", os: "windows", platform: "Windows 11", version: "26200", kernel: "", arch: "amd64", uptime: 3600, boot_time: 0, timezone: "Asia/Shanghai", offset: 8, cpu_model: "", cores: 8, threads: 16, mhz: 3200, memory: 34359738368 }, cpu: { percent: 18, per_core: [], user: 0, system: 0, idle: 0, model: "", cores: 8, threads: 16, mhz: 3200 }, memory: { total: 34359738368, used: 10737418240, free: 23622320128, available: 23622320128, cached: 0, percent: 31, swap_total: 0, swap_used: 0, swap_percent: 0 }, network: { upload_rate: 1024, download_rate: 4096, sent: 1048576, recv: 2097152, interfaces: [] }, disks: [{ mount: "C:", device: "C:", fstype: "NTFS", total: 500000000000, used: 200000000000, free: 300000000000, percent: 40, read_rate: 0, write_rate: 0 }], processes: [] }),
    } } };
    window.runtime = { EventsOn: (_name, callback) => { (window as any).__stateListener = callback; return () => {}; }, ClipboardGetText: async () => "", ClipboardSetText: async () => true, WindowMinimise: () => { (window as any).__minimised = true; }, WindowToggleMaximise: () => {}, WindowIsMaximised: async () => false, Quit: () => {} };
  }, { fake: state });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "主机总览" })).toBeVisible();
});

test("主机总览显示已连接设备并支持进入设备工作区", async ({ page }) => {
  await expect(page.getByText("在线设备")).toBeVisible();
  await expect(page.getByText("书房主机").first()).toBeVisible();
  await page.getByRole("button", { name: "进入工作区" }).first().click();
  await expect(page.getByText("CPU 负载")).toBeVisible();
  await expect(page.getByText("对端共享项目")).toBeVisible();
  await page.getByRole("tab", { name: "项目同步" }).click();
  await expect(page.getByRole("button", { name: "检查变更并同步" })).toBeVisible();
});

test("智能助手登录后可分析项目、拒绝命令并拖入图片", async ({ page }) => {
  await page.setViewportSize({ width: 1040, height: 820 });
  await page.evaluate(() => {
    const assistant: AssistantView = {
      signedIn: false, models: [], defaultModel: "",
      model: "", project: "", projectId: "", operation: "", status: "", error: "",
      messages: [], approval: null, runtime: { node: true, installed: true, version: "builtin" },
    };
    const app = window.go.main.App;
    app.AssistantState = async () => structuredClone(assistant);
    app.Assistant = async (command) => {
      if (command.action === "login") {
        assistant.signedIn = true;
        assistant.deepSeekModel = "deepseek-flash";
        assistant.defaultModel = "fixture-web";
        assistant.models = [{ value: "fixture-web", label: "网页模型", attr: { capabilities: { imageInput: true } } }];
      } else if (command.action === "open") {
        assistant.projectId = command.project;
        assistant.project = "LanProjectSync";
        assistant.model = command.model;
      } else if (command.action === "send") {
        assistant.messages.push({ role: "user", text: command.text, files: command.files?.map((file) => file.name) });
        if (command.files?.length) {
          (window as any).__assistantFiles = command.files;
          assistant.messages.push({ role: "assistant", text: "已根据上传图片作答" });
        } else if (command.analysisOnly) {
          assistant.projectProgress = { analysisOnly: true, detail: "已到本轮工具额度，可从未完成的步骤继续。" };
          const headings = Array.from({ length: 8 }, (_, i) => `项目分析检查项 ${i + 1}`);
          const table = [headings, headings.map(() => "---"), headings.map(() => "已检查")];
          assistant.messages.push({
            role: "assistant",
            text: "已自动读取 README.md\n\n" + table.map((row) => `| ${row.join(" | ")} |`).join("\n"),
          });
        } else {
          assistant.operation = "send";
          assistant.messages.push({ role: "assistant", text: "" });
          assistant.approval = { id: "fixture-approval", tool: "run_command", target: "LanProjectSync", detail: "检查工具链" };
        }
      } else if (command.action === "continue-project") {
        assistant.projectProgress = undefined;
        assistant.messages.push({ role: "assistant", text: "已从保存的阶段继续检查" });
      } else if (command.action === "approve" && command.approvalId === "fixture-approval") {
        assistant.operation = "";
        assistant.approval = null;
        assistant.messages[assistant.messages.length - 1].text = command.allow ? "命令已批准" : "已取消命令";
      }
    };
  });
  await page.getByRole("button", { name: "智能助手", exact: true }).click();
  await page.getByLabel("网页账号").fill("fixture-account");
  await page.getByLabel("网页密码", { exact: true }).fill("fixture-password");
  await page.getByRole("button", { name: "登录网页账号" }).click();
  await page.getByRole("button", { name: "选择工作范围" }).click();
  await page.getByRole("menuitemradio", { name: /LanProjectSync/ }).click();
  await page.getByRole("combobox", { name: "项目执行方式" }).selectOption("analysis");
  await page.getByRole("textbox", { name: "消息" }).fill("分析当前项目");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByText("已自动读取 README.md")).toBeVisible();
  const table = page.getByRole("region", { name: "表格", exact: true });
  await expect(table.getByRole("table")).toBeVisible();
  await expect(table.getByRole("columnheader")).toHaveCount(8);
  expect(await table.evaluate((element) => element.scrollWidth > element.clientWidth)).toBe(true);
  expect(await page.getByRole("region", { name: "智能助手", exact: true })
    .evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  await table.focus();
  await table.press("ArrowRight");
  await expect.poll(() => table.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0);
  await page.getByRole("button", { name: "继续只读任务" }).click();
  await expect(page.getByText("已从保存的阶段继续检查")).toBeVisible();
  await expect(page.getByRole("button", { name: "重新发送" })).toHaveCount(0);
  await page.getByRole("combobox", { name: "项目执行方式" }).selectOption("approval");
  await page.getByRole("textbox", { name: "消息" }).fill("检查工具链");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  const approval = page.getByRole("region", { name: "确认工具操作" });
  await expect(approval).toContainText("检查工具链");
  await approval.getByRole("button", { name: "拒绝", exact: true }).click();
  await expect(page.getByText("已取消命令")).toBeVisible();
  await expect(approval).toHaveCount(0);
  await page.getByRole("region", { name: "智能助手" }).evaluate((region) => {
    const dataTransfer = new DataTransfer();
    const pngHeader = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
    dataTransfer.items.add(new File([pngHeader], "figure.png", { type: "image/png" }));
    region.dispatchEvent(new DragEvent("drop", { dataTransfer, bubbles: true, cancelable: true }));
  });
  await expect(page.getByText("figure.png", { exact: true })).toBeVisible();
  await page.getByRole("textbox", { name: "消息" }).fill("说明这张图");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByText("已根据上传图片作答")).toBeVisible();
  expect(await page.evaluate(() => (window as any).__assistantFiles)).toEqual([
    { name: "figure.png", data: "data:image/png;base64,iVBORw0KGgo=" },
  ]);
});

test("设备文件管理框选范围后逐项完成上传", async ({ page }) => {
  await page.locator('nav[aria-label="主导航"]').getByRole("button", { name: "书房主机" }).click();
  await page.getByRole("tab", { name: "文件管理" }).click();
  await expect(page.getByText("本机 · LanProjectSync")).toBeVisible();
  await expect(page.getByText("书房主机 · LanProjectSync")).toBeVisible();
  await expect(page.getByText("README.md").first()).toBeVisible();
  const localFiles = page.getByRole("listbox", { name: /本机/ });
  const entries = localFiles.getByRole("option");
  await entries.nth(0).click();
  await entries.nth(1).click({ modifiers: ["Shift"] });
  await expect(page.getByText("已选 2 项")).toBeVisible();
  await page.getByRole("button", { name: /上传 2 项/ }).click();
  await expect(page.getByText("最近任务已完成")).toBeVisible();
  expect(await page.evaluate(() => (window as any).__transferCalls)).toEqual([
    ["directory", "", "D:\\code\\LanProjectSync\\docs"],
    ["file", "README.md", "D:\\code\\LanProjectSync\\README.md"],
  ]);
});

test("设备远程终端空状态可打开新建终端对话框", async ({ page }) => {
  await page.locator('nav[aria-label="主导航"]').getByRole("button", { name: "书房主机" }).click();
  await page.getByRole("tab", { name: "远程终端" }).click();
  await expect(page.getByText("书房主机 · 远程终端")).toBeVisible();
  await expect(page.getByLabel("终端列表")).toBeVisible();
  await expect(page.getByText("暂无终端")).toBeVisible();
  await page.getByRole("button", { name: "新建终端" }).last().click();
  await expect(page.getByRole("dialog").getByText("设备")).toBeVisible();
});

test("文件编辑忽略已关闭文件的读取结果，读取失败时禁止保存", async ({ page }) => {
  await page.evaluate(() => {
    const bridge = window.go.main.App;
    const originalList = bridge.LocalFiles;
    bridge.LocalFiles = async (path) => {
      const listing = await originalList(path);
      return {
        ...listing,
        entries: [...listing.entries, { ...listing.entries[1], name: "SECOND.txt", path: path + "\\SECOND.txt" }],
      };
    };
    bridge.ReadLocalText = async (path) => {
      if (path.endsWith("README.md")) {
        return new Promise((resolve) => {
          (window as any).__finishFirstRead = () => resolve({ content: "first file", hash: "first-hash", size: 10, modified: 0 });
        });
      }
      throw new Error("文件读取失败");
    };
  });
  await page.locator('nav[aria-label="主导航"]').getByRole("button", { name: "书房主机" }).click();
  await page.getByRole("tab", { name: "文件管理" }).click();
  const localFiles = page.getByRole("listbox", { name: /本机/ });
  await localFiles.getByRole("option").filter({ hasText: "README.md" }).dblclick();
  await expect(page.getByText("正在读取文件", { exact: true })).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "关闭", exact: true }).last().click();
  await localFiles.getByRole("option").filter({ hasText: "SECOND.txt" }).dblclick();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText(/文件读取失败/)).toBeVisible();
  await page.evaluate(() => (window as any).__finishFirstRead());
  await expect(dialog.getByRole("button", { name: "保存" })).toBeDisabled();
  await expect(dialog.getByText("first file", { exact: true })).toHaveCount(0);
});

test("Ctrl+K 命令面板可搜索并跳转页面", async ({ page }) => {
  await page.keyboard.press("Control+k");
  const search = page.getByLabel("命令面板搜索");
  await expect(search).toBeVisible();
  await search.fill("异地组网");
  await page.getByRole("option", { name: /异地组网/ }).click();
  await expect(page.getByRole("heading", { name: "异地组网" })).toBeVisible();
});

test("设置页显示应用日志", async ({ page }) => {
  await page.getByRole("button", { name: "软件设置" }).first().click();
  await page.getByRole("button", { name: "日志" }).click();
  await expect(page.getByText("[info] 应用已启动")).toBeVisible();
});

test("设置页包含终端外观", async ({ page }) => {
  await page.getByRole("button", { name: "软件设置" }).first().click();
  await page.getByRole("button", { name: "终端", exact: true }).click();
  await expect(page.getByText("字体", { exact: true })).toBeVisible();
  await expect(page.getByText("光标闪烁")).toBeVisible();
});

test("状态栏可打开托管终端", async ({ page }) => {
  await page.getByRole("button", { name: /托管终端/ }).last().click();
  await expect(page.getByRole("dialog").getByText("访问申请", { exact: false })).toBeVisible();
  await expect(page.getByText("当前没有托管会话")).toBeVisible();
});

test("1040 窗口下侧栏不越界且页面无横向滚动", async ({ page }) => {
  await page.setViewportSize({ width: 1040, height: 760 });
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

test("侧栏可用键盘折叠，保留设备和工具入口并记住状态", async ({ page }) => {
  await page.setViewportSize({ width: 1040, height: 700 });
  const nav = page.getByRole("navigation", { name: "主导航" });
  const collapse = nav.getByRole("button", { name: "收起侧边栏" });
  const expand = nav.getByRole("button", { name: "展开侧边栏" });
  const device = nav.getByRole("button", { name: "书房主机" });
  const deviceName = device.getByText("书房主机", { exact: true });
  const expandedWidth = await nav.evaluate((element) => element.clientWidth);

  await expect(deviceName).toBeVisible();
  await collapse.press("Enter");
  await expect(expand).toHaveAttribute("aria-expanded", "false");
  await expect(expand).toBeFocused();
  await expect(deviceName).toBeHidden();
  expect(await nav.evaluate((element) => element.clientWidth)).toBeLessThan(expandedWidth - 100);

  await page.evaluate(async () => {
    const current = await (window as any).go.main.App.State();
    current.terminal.requests = [{ id: "terminal-1", state: "waiting" }];
    (window as any).__stateListener(current);
  });
  const receive = nav.getByRole("button", { name: "接收审批" });
  await expect(receive.getByText("1", { exact: true })).toBeVisible();

  await nav.getByRole("button", { name: "侧栏添加设备" }).click();
  const addDevice = page.getByRole("dialog", { name: "添加协作设备" });
  await expect(addDevice).toBeVisible();
  await addDevice.getByRole("button", { name: "取消" }).click();

  await device.hover();
  await expect(page.getByRole("tooltip").filter({ hasText: "书房主机 · 已连接" })).toBeVisible();
  await device.click();
  await expect(device).toHaveAttribute("aria-current", "page");
  await expect(nav.getByRole("button", { name: "论文写作" })).toBeVisible();
  await expand.press("Space");
  await expect(deviceName).toBeVisible();
  await expect(device).toHaveAttribute("aria-current", "page");
  await collapse.click();

  await page.reload();
  await expect(expand).toBeVisible();
  await expect(deviceName).toBeHidden();
});

test("设置页在空数组为 null 时仍可渲染", async ({ page }) => {
  await page.waitForFunction(() => typeof (window as any).__stateListener === "function");
  await page.evaluate(async () => {
    const app = (window as any).go?.main?.App;
    if (!app) return;
    const current = await app.State();
    current.projects = null;
    current.sync_authorizations = null;
    (window as any).__stateListener(current);
  });
  await page.getByRole("button", { name: "软件设置" }).first().click();
  await expect(page.getByLabel("设备名称")).toBeVisible();
  await expect(page.getByText("本机证书指纹")).toBeVisible();
});

test("无边框窗口控制按钮可用", async ({ page }) => {
  await expect(page.getByRole("button", { name: "最小化" })).toBeVisible();
  await expect(page.getByRole("button", { name: "最大化" })).toBeVisible();
  await expect(page.getByRole("button", { name: "关闭" })).toBeVisible();
  await page.getByRole("button", { name: "最小化" }).click();
  expect(await page.evaluate(() => (window as any).__minimised)).toBe(true);
});
