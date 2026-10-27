import { test, expect } from "@playwright/test";

const created = Math.floor(Date.now() / 1000) - 8 * 24 * 3600;

const state = {
  name: "邻同步",
  mappings: {},
  projects: [{ id: "p1", name: "DMSFusion", path: "C:\\Demo", excludes: [] }],
  devices: [
    {
      id: "peer1",
      name: "LabPC",
      address: "192.168.1.20:47831",
      connected: true,
      favorite: false,
      seen: Math.floor(Date.now() / 1000),
      verified: true,
    },
  ],
  connections: [
    { id: "peer1", name: "LabPC", address: "192.168.1.20:47831", projects: [{ id: "r1", name: "DMSFusion" }] },
  ],
  peer: {
    id: "peer1",
    name: "LabPC",
    projects: [{ id: "r1", name: "DMSFusion", excludes: [] }],
  },
  pairing: null,
  busy: false,
  receiving: false,
  message: "准备就绪",
  error: "",
  progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 },
  preview: null,
  jobs: [],
  active_job: null,
  backups: [],
  conflicts: [],
  retries: [],
  snapshot: [{ id: "s1", project: "DMSFusion", root: "\\\\?\\GLOBALROOT\\Device\\HarddiskVolumeShadowCopy1\\Demo", created }],
  snapshot_available: true,
  resumes: [],
  auto_sync: [],
  parallel: 32,
  backup_enabled: false,
  full_check: false,
  code: "0123456789abcdef0123456789abcdef",
  port: 47831,
  logs: [],
  version: "0.4.0",
  update: {
    current_version: "0.4.0",
    latest_version: "",
    source: "",
    source_name: "",
    gitee_version: "",
    gitee_sequence: 0,
    gitee_available: false,
    downgrade: false,
    available: false,
    status: "已是最新版本",
    error: "",
    notes: "",
    progress: 0,
    total: 0,
    downloaded: false,
    can_install: false,
    has_key: false,
    last_checked: 0,
    preferences: { auto_check: true, auto_download: false },
  },
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript((fixture) => {
    (window as any).go = {
      main: {
        App: {
          State: async () => fixture,
          Action: async () => undefined,
          Files: async () => ({ rows: [], total: 0 }),
          PreviewFiles: async () => ({ rows: [], total: 0, all: 0, page: 0, counts: { new: 0, overwrite: 0, delete: 0 }, dirs: [] }),
          OpenBrowser: async () => undefined,
          Terminal: async () => ({ sessions: [] }),
          FileRoots: async () => [{ id: "project:p1", name: "项目 · DMSFusion", path: "C:\\Demo", kind: "project", writable: true }],
          LocalFiles: async (path: string) => ({
            path,
            parent: "",
            entries: [{ name: "demo.txt", path: path + "\\demo.txt", dir: false, link: false, size: 12, modified: 0, mode: "-rw" }],
            truncated: false,
            read_only: false,
          }),
          RemoteFiles: async (_project: string, path: string) => ({
            path,
            parent: "",
            entries: [{ name: "remote.txt", path: path + "/remote.txt", dir: false, link: false, size: 24, modified: 0, mode: "-rw" }],
            truncated: false,
            read_only: true,
          }),
          ReadLocalText: async () => ({ content: "hello from local", hash: "hash", size: 16, modified: 0 }),
          WriteLocalText: async () => undefined,
          ReadRemoteText: async () => ({ content: "hello from remote", hash: "hash", size: 17, modified: 0 }),
          WriteRemoteText: async () => undefined,
        },
      },
    };
    (window as any).runtime = {
      EventsOn: () => () => undefined,
      ClipboardGetText: async () => "",
      ClipboardSetText: async () => true,
    };
  }, state);
  await page.goto("/");
});

test("默认进入主机总览并显示已连接设备", async ({ page }) => {
  await expect(page.getByRole("heading", { name: "设备总览" })).toBeVisible();
  await expect(page.getByText("LabPC").first()).toBeVisible();
});

test("项目同步页展示高级选项与待处理快照", async ({ page }) => {
  await page.getByRole("button", { name: "项目同步", exact: true }).click();
  await expect(page.getByRole("heading", { name: "同步项目" })).toBeVisible();

  await page.getByText("高级选项").click();
  const options = page.locator(".advanced-options .option-row");
  await expect(options).toHaveCount(2);
  await expect(page.getByText("镜像同步", { exact: true })).toBeVisible();
  await expect(page.getByText("一致性快照", { exact: true })).toBeVisible();

  await expect(page.getByText("待处理快照 1")).toBeVisible();
  await page.getByRole("button", { name: "清理过期" }).click();
  await expect(page.getByText("只删除超过 7 天且不属于续传会话的快照", { exact: false })).toBeVisible();
});

test("没有项目时引导先添加本机项目", async ({ page }) => {
  await page.addInitScript(() => {
    const empty = { projects: [], devices: [], peer: null, snapshot: [], snapshot_available: false };
    const original = (window as any).go.main.App.State;
    (window as any).go.main.App.State = async () => ({ ...(await original()), ...empty });
  });
  await page.reload();
  await page.getByRole("button", { name: "项目同步", exact: true }).click();
  await expect(page.getByText("先添加本机项目")).toBeVisible();
  await expect(page.locator(".sync-welcome").getByRole("button", { name: "添加项目" })).toBeVisible();
});

test("文件管理页并排浏览本机与对端", async ({ page }) => {
  await page.getByRole("button", { name: "文件管理", exact: true }).click();
  await expect(page.locator(".exp-pane")).toHaveCount(2);
  await expect(page.locator(".root-select").first()).toHaveValue("C:\\Demo");
  await expect(page.getByText("demo.txt")).toBeVisible();

  // 对端面板要先选主机才会去拉 RemoteFiles，选完才该出现对端的文件。
  await page.getByRole("combobox", { name: "选择对端主机" }).selectOption({ label: "LabPC" });
  await page.getByRole("combobox", { name: "选择对端项目" }).selectOption({ label: "DMSFusion" });
  await expect(page.getByText("remote.txt")).toBeVisible();
});

test("双击文件打开内置编辑器", async ({ page }) => {
  await page.getByRole("button", { name: "文件管理", exact: true }).click();
  await page.locator('.exp-tile:has-text("demo.txt")').first().dblclick();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog.getByText("demo.txt").first()).toBeVisible();
  await expect(dialog.getByRole("button", { name: "保存" })).toBeVisible();
  await expect(dialog.locator("footer").getByRole("button", { name: "关闭" })).toBeVisible();
});

test("navigation icons load", async ({ page }) => {
  const broken = await page.locator("nav img").evaluateAll((images) =>
    images.filter((image) => !(image as HTMLImageElement).complete || (image as HTMLImageElement).naturalWidth === 0).map((image) => image.getAttribute("src")),
  );
  expect(broken).toEqual([]);
});

test("sync preview supports status filters, directory jump and selection undo", async ({ page }) => {
  await page.addInitScript(() => {
    const app = (window as any).go.main.App;
    const originalState = app.State;
    const allRows = [
      { path: "src/new.go", op: "copy", status: "new", kind: "file", depth: 2, size: 12 },
      { path: "src/old.go", op: "copy", status: "overwrite", kind: "file", depth: 2, size: 8 },
      { path: "src/gone.go", op: "delete", status: "delete", kind: "file", depth: 2 },
      { path: "src", op: "scope", status: "", kind: "dir", depth: 1, count: 3 },
    ];
    app.State = async () => ({
      ...(await originalState()),
      preview: {
        id: "preview-e2e",
        kind: "project",
        name: "DMSFusion",
        summary: { copy: 3, mkdir: 0, delete: 1, bytes: 20 },
        count: allRows.length,
      },
    });
    app.PreviewFiles = async (_id: string, page: number, search: string, status: string, kind: string, dir: string) => {
      let rows = allRows;
      if (search) rows = rows.filter((row) => row.path.toLowerCase().includes(search.toLowerCase()));
      if (status) rows = rows.filter((row) => row.status === status);
      if (kind) rows = rows.filter((row) => row.kind === kind);
      if (dir) rows = rows.filter((row) => row.path === dir || row.path.startsWith(dir + "/"));
      const counts = { new: 1, overwrite: 1, delete: 1 };
      return { rows: rows.slice(page * 100, page * 100 + 100), total: rows.length, all: allRows.length, page, counts, dirs: ["src"] };
    };
  });
  await page.reload();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await expect(page.getByText("src/old.go")).toBeVisible();

  await page.getByRole("button", { name: "新增", exact: true }).click();
  await expect(page.getByText("src/new.go")).toBeVisible();
  await expect(page.getByText("src/old.go")).toHaveCount(0);

  await page.getByPlaceholder("搜索目录 / 文件，支持 * 通配符").fill("new");
  await expect(page.getByText("src/new.go")).toBeVisible();
  await page.getByPlaceholder("搜索目录 / 文件，支持 * 通配符").fill("");
  await page.getByRole("button", { name: "全部", exact: true }).click();
  await page.getByRole("button", { name: "src", exact: true }).click();
  await expect(page.getByPlaceholder("跳转到目录，如 src/components")).toHaveValue("src");

  const checkbox = page.getByLabel("选择 src/new.go");
  await checkbox.check();
  await expect(checkbox).toBeChecked();
  await page.getByRole("button", { name: "撤销上一步" }).click();
  await expect(checkbox).not.toBeChecked();
});
