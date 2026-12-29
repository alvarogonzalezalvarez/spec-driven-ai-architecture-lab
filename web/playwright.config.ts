import { defineConfig, devices } from "@playwright/test";

// The tests run against the throwaway Compose stack that `mise run e2e` brings
// up, which says where it listens. No webServer: Playwright never starts the
// app. The issuer of the mock provider is one URL for the app and the browser,
// so the browser resolves its host name to this machine.
// The only part of Node used here, declared instead of depending on @types/node.
declare const process: { env: Record<string, string | undefined> };

const oidcHost = process.env.E2E_OIDC_HOST;

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: true,
  // Explicit: the html reporter can keep the terminal waiting on a report server.
  reporter: "list",
  use: {
    baseURL: process.env.E2E_BASE_URL ?? "http://127.0.0.1:8080",
    // The tests look for the English texts.
    locale: "en-US",
    launchOptions: {
      args: oidcHost ? [`--host-resolver-rules=MAP ${oidcHost} 127.0.0.1`] : [],
    },
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
