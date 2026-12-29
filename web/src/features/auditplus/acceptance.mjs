import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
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
  acceptDownloads: true,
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
const tab = (name) => page.getByRole('tab', { name }).click();
const download = async (name) => {
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    button(name).click(),
  ]);
  assert.match(download.suggestedFilename(), /^audit-[0-9a-z-]+\.jsonl$/);
  const raw = await readFile(await download.path(), 'utf8');
  assert.ok(
    raw &&
      !raw.includes('19900000001') &&
      !raw.includes('127.0.0.1') &&
      !raw.includes('csrfToken'),
  );
  return raw
    .trim()
    .split('\n')
    .map((row) => JSON.parse(row));
};
try {
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await button('获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button('登录').click();
  await expect(page.locator('header')).toBeVisible();
  await page.goto(origin + '/#/auditplus');
  await page.getByLabel('操作标识').fill('Login');
  await button('查询').click();
  await expect(button('查看详情')).toHaveCount(1);
  await button('查看详情').click();
  await expect(dialog).toContainText('/v1/auth/sessions');
  await page.keyboard.press('Escape');
  const selected = await download('导出当前结果');
  assert.equal(selected.length, 1);
  assert.equal(selected[0].kind, 'login');
  assert.equal(selected[0].action, 'Login');
  await tab('归档与校验');
  await button('归档设置').click();
  await dialog.getByRole('switch').click();
  await dialog.getByLabel('建议保留天数').fill('45');
  await button('保存设置').click();
  await expect(page.getByText('45 天', { exact: true })).toBeVisible();
  await button('立即归档').click();
  const archive = await download('下载档案');
  assert.ok(archive.length > selected.length);
  assert.ok(archive.some((row) => row.action === 'SaveAuditPlan'));
  await button('完整性校验').click();
  await button('开始校验').click();
  await expect(page.getByText('完整性校验通过')).toBeVisible();
  await tab('文件日志');
  await button('查看日志').click();
  await dialog.getByLabel('文件内检索').fill('SaveAuditPlan');
  await dialog.getByLabel('日志级别').click();
  await page.getByText('信息', { exact: true }).click();
  await button('检索').click();
  await expect(dialog.locator('pre')).not.toContainText('"action":"Login"');
  const lines = await download('下载所选日志');
  assert.ok(
    lines.length &&
      lines.every(
        (v) => v.action === 'SaveAuditPlan' && v.result === 'success',
      ),
  );
  await page.keyboard.press('Escape');
  await page.setViewportSize({ width: 390, height: 824 });
  await tab('审计记录');
  await expect(button('查看详情').first()).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    )
    .toBe(true);
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
