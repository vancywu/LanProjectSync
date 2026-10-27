import { defineConfig } from "@playwright/test";

// Playwright (and npm) force colors, so an inherited NO_COLOR makes every
// child process print "NO_COLOR ignored" warnings. Tests do not need colors.
delete process.env.NO_COLOR;

export default defineConfig({
  testDir: "./e2e",
  timeout: 30_000,
  fullyParallel: false,
  reporter: [["list"]],
  use: {
    baseURL: "http://127.0.0.1:4173",
    channel: "msedge",
    headless: true,
    trace: "retain-on-failure",
  },
  // 用 dist 产物起服务：dev server 会掩盖只在构建后才出现的问题（资源路径、Tree-shaking、
  // vue-tsc 之外的模板编译错误）。verify.ps1 -Full 会先 npm run build 再跑这档。
  webServer: {
    command: "npm run preview -- --port 4173 --strictPort",
    url: "http://127.0.0.1:4173",
    reuseExistingServer: false,
    timeout: 120_000,
  },
});
