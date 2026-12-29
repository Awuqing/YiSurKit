import assert from 'node:assert/strict';
import { chromium, expect } from '@playwright/test';
const origin = process.argv[2];
assert.match(origin, /^http:\/\/(127\.0\.0\.1|\[::1\]):\d+$/);
const browser = await chromium.launch({
  channel: process.env.PLAYWRIGHT_CHANNEL,
});
const context = await browser.newContext({
  locale: 'zh-CN',
  reducedMotion: 'reduce',
  serviceWorkers: 'block',
});
await context.route('**/*', (r) =>
  new URL(r.request().url()).origin === origin ? r.continue() : r.abort(),
);
const page = await context.newPage();
const errors = [];
page.on('pageerror', () => errors.push('页面异常'));
page.setDefaultTimeout(7000);
const button = (name) =>
  page.getByRole('button', {
    name: new RegExp('^' + name.split('').join('\\s*') + '$'),
  });
const dialog = page.getByRole('dialog');
const completed = page.getByText('已完成', { exact: true });
const tab = (name) => page.getByRole('tab', { name }).click();
try {
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await button('获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button('登录').click();
  await expect(page.locator('header')).toBeVisible();
  await page.goto(origin + '/#/maintenance');
  await tab('版本与迁移');
  await expect(
    page.getByText('kit.maintenance', { exact: true }).first(),
  ).toBeVisible();
  await tab('备份与演练');
  await button('备份计划').click();
  await dialog.getByRole('switch').click();
  await dialog.getByLabel('间隔小时数').fill('3');
  await button('保存计划').click();
  await expect(page.getByText(/下次备份/)).toBeVisible();
  await button('立即备份').click();
  await expect(completed).toHaveCount(1, { timeout: 13000 });
  await button('查看记录').click();
  await expect(dialog).toContainText('密文 SHA-256');
  await expect(dialog.locator('.ant-descriptions')).toContainText(
    /[0-9a-f]{64}/,
  );
  await page.keyboard.press('Escape');
  await button('重新校验').click();
  await expect(completed).toHaveCount(2, { timeout: 13000 });
  await button('恢复演练').click();
  await expect(button('开始演练')).toBeDisabled();
  const id = await dialog.locator('.yk-id-full > span').first().innerText();
  await dialog.getByLabel('输入快照编号确认').fill(id);
  await button('开始演练').click();
  await expect(completed).toHaveCount(3, { timeout: 13000 });
  await button('升级预检').click();
  await dialog.getByLabel('计划升级版本').fill('v2.77');
  await button('开始预检').click();
  await expect(completed).toHaveCount(4, { timeout: 13000 });
  await tab('升级记录');
  await button('登记失败并演练回退').click();
  await expect(button('确认回退演练')).toBeDisabled();
  await dialog.getByLabel('输入回退快照编号').fill(id);
  await button('确认回退演练').click();
  await expect(page.getByText('通过', { exact: true })).toHaveCount(2, {
    timeout: 13000,
  });
  await tab('数据清理');
  await button('执行清理').click();
  await button('确认维护').click();
  await button('放回历史列表').click();
  await button('确认放回').click();
  await expect(button('放回历史列表')).toHaveCount(0);
  await tab('备份与演练');
  await page.setViewportSize({ width: 390, height: 824 });
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    )
    .toBe(true);
  await expect(completed).toHaveCount(5);
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
