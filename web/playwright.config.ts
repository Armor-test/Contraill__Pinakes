import { defineConfig, devices } from '@playwright/test'

// Runs against an already running stack (`docker compose up`), not a dev server.
export default defineConfig({
  testDir: 'e2e',
  use: { baseURL: process.env.PINAKES_E2E_URL ?? 'http://localhost:8080', trace: 'retain-on-failure' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})
