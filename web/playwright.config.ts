import { defineConfig, devices } from '@playwright/test'

// Runs against an already running stack (`docker compose up`), not a dev server.
export default defineConfig({
  testDir: 'e2e',
  use: { baseURL: process.env.PINAKES_E2E_URL ?? 'http://localhost:8080', trace: 'retain-on-failure' },
  projects: [
    {
      name: 'chromium',
      use: {
        ...devices['Desktop Chrome'],
        // Optional system browser (e.g. /usr/bin/chromium) instead of Playwright's download.
        launchOptions: { executablePath: process.env.PINAKES_E2E_CHROMIUM || undefined },
      },
    },
  ],
})
