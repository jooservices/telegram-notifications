import { defineConfig, devices } from "@playwright/test";

// The real stack: e2e/serve.mjs starts a Telegram mock, migrates an isolated schema and runs the built API with the embedded console.
// Only Telegram is mocked. Run through scripts/dev/e2e-browser so the browser lives on the E2E server and reaches this port by tunnel.
export const port = 18480;

export default defineConfig({
  testDir: "./e2e",
  testMatch: "*.spec.ts",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: "list",
  timeout: 60_000,
  use: { ...devices["Desktop Chrome"], baseURL: `http://localhost:${port}`, trace: "off" },
  webServer: { command: "node e2e/serve.mjs", url: `http://127.0.0.1:${port}/health/ready`, reuseExistingServer: false, timeout: 60_000, gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 } },
});
