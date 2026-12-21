import { defineConfig, devices } from "@playwright/test";

// AC-19 runs against the Compose stack, which `mise run e2e` brings up (or finds
// up). No webServer: Playwright never starts the app. The app listens on
// 127.0.0.1:8080 (spec 01, Docker Compose).
export default defineConfig({
  testDir: "./e2e",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: true,
  // Explicit: the html reporter can keep the terminal waiting on a report server.
  reporter: "list",
  use: {
    baseURL: "http://127.0.0.1:8080",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
