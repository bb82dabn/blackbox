import { defineConfig } from '@playwright/test'
import fs from 'fs'

// Prefer an explicit CHROME_PATH, then system Chrome/Chromium when present,
// otherwise fall back to Playwright's bundled Chromium (after
// `npx playwright install chromium`).
const systemCandidates = ['/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser']
const systemChrome = systemCandidates.find((p) => {
  try {
    return fs.existsSync(p)
  } catch {
    return false
  }
})
const executablePath = process.env.CHROME_PATH || systemChrome

export default defineConfig({
  testDir: './tests/e2e',
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: process.env.BLACKBOX_E2E_URL || 'http://127.0.0.1:17072',
    viewport: { width: 1440, height: 900 },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
    launchOptions: {
      ...(executablePath ? { executablePath } : {}),
      args: ['--no-sandbox', '--disable-dev-shm-usage'],
    },
  },
  projects: [
    { name: 'desktop', use: { viewport: { width: 1440, height: 900 } } },
    { name: 'tablet', use: { viewport: { width: 820, height: 1180 } }, grep: /@responsive/ },
    { name: 'mobile', use: { viewport: { width: 390, height: 844 } }, grep: /@responsive/ },
  ],
})
