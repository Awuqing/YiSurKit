import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: 'e2e',
  globalSetup: './e2e/baseline.ts',
  workers: 1,
  retries: 0,
  timeout: 55_000,
  reporter: 'line',
  outputDir: process.env.YISURKIT_RESULTS || 'test-results',
  use: {
    channel: process.env.PLAYWRIGHT_CHANNEL,
    actionTimeout: 5500,
    locale: 'zh-CN',
    reducedMotion: 'reduce',
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
});
