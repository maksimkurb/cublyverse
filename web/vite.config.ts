import { createReadStream, existsSync, statSync } from "node:fs";
import { resolve } from "node:path";

import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vitest/config";

// Tests render times on the browser clock: pin it so they do not depend on the
// machine they run on.
process.env.TZ = "Europe/Moscow";

// Serves web/.lab-models/ (gitignored, filled by scripts/fetch-lab-model.sh) at
// /lab-models/ for the F0-1 prototype. Dev server only: nothing reaches `dist`.
function labModels(): Plugin {
  return {
    name: "cublyverse-lab-models",
    apply: "serve",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const match = /\/lab-models\/([\w.-]+)(?:\?.*)?$/.exec(req.url ?? "");
        const file = match ? resolve(".lab-models", match[1]) : "";
        if (!match || !existsSync(file)) {
          next();
          return;
        }
        res.setHeader("Content-Type", "application/gzip");
        res.setHeader("Content-Length", statSync(file).size);
        createReadStream(file).pipe(res);
      });
    },
  };
}

// The backend the dev server proxies to.
const backend = "http://127.0.0.1:8080";

export default defineConfig({
  // The Go binary serves the build under /app/, so every asset URL must be
  // relative to that prefix.
  base: "/app/",
  plugins: [react(), labModels()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": { target: backend, changeOrigin: false },
      "/auth": { target: backend, changeOrigin: false },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    restoreMocks: true,
  },
});
