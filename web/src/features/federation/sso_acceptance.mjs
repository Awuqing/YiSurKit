import assert from 'node:assert/strict';
import { chromium, expect } from '@playwright/test';

const origin = process.argv[2];
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
const browser = await chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL });
try {
  const context = await browser.newContext({
    locale: 'zh-CN',
    serviceWorkers: 'block',
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  page.setDefaultTimeout(7000);
  const errors = [];
  page.on('pageerror', () => errors.push('页面异常'));
  await context.route('**/*', (route) =>
    new URL(route.request().url()).origin === origin ? route.continue() : route.abort(),
  );
  const button = (text) =>
    page.getByRole('button', { name: new RegExp('^' + text.split('').join('\\s*') + '$') });
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await button('获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button('登录').click();
  await expect(button('账号菜单')).toBeVisible();
  await page.goto(origin + '/#/federation');
  await button('通知记录').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('统一退出', { exact: true })).toBeVisible();
  await expect(dialog).toContainText('HTTP 503');
  await button('重试').click();
  const popconfirm = page.locator('.ant-popconfirm:visible');
  await popconfirm.getByRole('button', { name: /确\s*定|OK/ }).click();
  await expect(page.getByText('已安排重试')).toBeVisible();
  await button('刷新').click();
  await expect(dialog.getByText('已送达', { exact: true })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 850 });
  await expect(dialog).toContainText('HTTP 202');
  await expect.poll(() => page.evaluate(() =>
    document.documentElement.scrollWidth <= window.innerWidth,
  )).toBe(true);
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
