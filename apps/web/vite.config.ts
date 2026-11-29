import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// Dev server on 3600 (repository digit 6, .agents/context/standards/ports.md); /api goes to the
// API on 5600. The production build is served by apps/api (Option B), never by Vite.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 3600,
    strictPort: true,
    proxy: { "/api": "http://localhost:5600" },
  },
  build: {
    // Hashed asset names; no inline script or style, so the strict CSP holds.
    assetsInlineLimit: 0,
    sourcemap: false,
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    css: false,
  },
});
