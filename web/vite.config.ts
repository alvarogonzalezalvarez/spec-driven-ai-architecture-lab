import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The Go server listens on :8080 (spec 01). The dev server proxies the Connect
// routes (/giftlist.*) there so the SPA and its API share one origin.
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      "/giftlist.": "http://127.0.0.1:8080",
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["src/test-setup.ts"],
  },
});
