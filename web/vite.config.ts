// SPDX-License-Identifier: AGPL-3.0-only
/// <reference types="vitest/config" />
import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

// The Go binary embeds internal/webui/dist. go:embed needs the directory to
// exist in a fresh checkout, so it keeps a .gitkeep that the build restores.
const outDir = resolve(import.meta.dirname, "../internal/webui/dist");
const backend = process.env.DISPLAYLAB_BACKEND ?? "http://127.0.0.1:8710";

function keepEmbedDir(): Plugin {
  return {
    name: "displaylab-keep-embed-dir",
    apply: "build",
    closeBundle() {
      writeFileSync(resolve(outDir, ".gitkeep"), "");
    },
  };
}

export default defineConfig({
  plugins: [react(), keepEmbedDir()],
  build: {
    outDir,
    emptyOutDir: true,
    target: "es2022",
    sourcemap: false,
    // No inline scripts or styles: the server's CSP forbids them.
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
  },
  // Development only: the backend accepts requests only for its own host
  // and origin (DNS-rebinding and cross-site protection), so the proxy
  // presents them as coming from the backend's origin.
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": {
        target: backend,
        ws: true,
        changeOrigin: true,
        configure: (proxy) => {
          proxy.on("proxyReq", (req) => {
            if (req.getHeader("origin") !== undefined) req.setHeader("origin", backend);
          });
          proxy.on("proxyReqWs", (req) => {
            req.setHeader("origin", backend);
          });
        },
      },
    },
  },
  test: {
    include: ["src/**/*.test.ts"],
    environment: "node",
  },
});
