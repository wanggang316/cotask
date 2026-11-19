import { defineConfig } from "@playwright/test";
import { API_URL, STORAGE_FILE, WEB_PORT, WEB_URL } from "./e2e/world";

/**
 * End-to-end tests of the web app against the real server and the real
 * daemon, with a scripted agent CLI. `e2e/global-setup.ts` starts them.
 *
 *   pnpm --filter @cotask/web e2e
 */
export default defineConfig({
  testDir: "./e2e",
  testMatch: /.*\.spec\.ts/,
  // The tests share one server and one agent, so they run one after another.
  workers: 1,
  fullyParallel: false,
  timeout: 60_000,
  expect: { timeout: 20_000 },
  retries: 0,
  reporter: [["list"]],
  globalSetup: "./e2e/global-setup.ts",
  globalTeardown: "./e2e/global-teardown.ts",
  use: {
    baseURL: WEB_URL,
    storageState: STORAGE_FILE,
    viewport: { width: 1440, height: 900 },
    trace: "retain-on-failure",
  },
  webServer: {
    command: `pnpm exec vite --port ${WEB_PORT} --strictPort`,
    url: WEB_URL,
    env: { VITE_API_URL: API_URL },
    reuseExistingServer: false,
    timeout: 60_000,
  },
});
