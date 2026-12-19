import { defineConfig } from "vitest/config";
import { fileURLToPath, URL } from "node:url";
import react from "@vitejs/plugin-react";

// The Go host embeds this bundle, so asset URLs stay relative. Fluent UI and
// xterm are split into their own chunks: both are large, change rarely, and
// benefit from browser caching between app updates.
export default defineConfig({
  plugins: [react()],
  base: "./",
  resolve: {
    // Keep resolved source paths stable in restricted Windows workspaces where
    // Node's native realpath syscall can be denied even when the file is readable.
    preserveSymlinks: true,
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  build: {
    target: "es2022",
    license: { fileName: "FRONTEND-LICENSES.md" },
    chunkSizeWarningLimit: 900,
    rollupOptions: {
      output: {
        manualChunks(id: string) {
          if (id.includes("node_modules/@xterm")) return "xterm";
          if (id.includes("node_modules/@fluentui")) return "fluent";
          if (id.includes("node_modules/@codemirror") || id.includes("node_modules/codemirror")) return "codemirror";
          if (id.includes("node_modules/react")) return "react";
        },
      },
    },
  },
  test: {
    environment: "happy-dom",
    globals: true,
    setupFiles: ["src/test/setup.ts"],
    include: ["src/**/*.spec.{ts,tsx}"],
    exclude: ["e2e/**"],
    restoreMocks: true,
    css: false,
  },
});
