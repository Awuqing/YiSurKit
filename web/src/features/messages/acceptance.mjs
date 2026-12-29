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
const tab = (name) => page.getByRole('tab', { name }).click();
const modal = page.getByRole('dialog');
try {
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await button('获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button('登录').click();
  await expect(page.locator('header')).toBeVisible();
  await page.goto(origin + '/#/messages');
  await tab('通知偏好');
  await button('保存偏好').click();
  await expect(page.getByText('偏好已保存')).toBeVisible();
  await button('添加推送设备').click();
  await modal.getByLabel('设备名称').fill('接收测试');
  await modal.getByLabel('新推送标识').fill('mock-notification-device');
  await button('确认绑定').click();
  await expect(page.getByText(/接收测试/)).toBeVisible();
  await button('移除推送设备').click();
  await page.locator('.ant-popconfirm').getByRole('button').last().click();
  await expect(page.getByText(/接收测试/)).toHaveCount(0);
  await tab('通知模板');
  await button('新建模板').click();
  await modal.getByLabel('模板标识').fill('monthly');
  await modal.getByLabel('默认标题').fill('通知预览');
  await modal.getByLabel('默认正文').fill('欢迎 {{user}}');
  await button('预览内容').click();
  await expect(modal.locator('.ant-alert')).toContainText('欢迎');
  await button('试发给我').click();
  await button('确认试发').click();
  await expect(modal.getByText(/试发结果.*已送达/)).toBeVisible();
  await modal.getByRole('switch').click();
  await button('保存版本').click();
  await expect(page.getByText('monthly', { exact: true })).toBeVisible();
  await tab('渠道与签名');
  await button('绑定短信模板').click();
  const template = modal.getByRole('combobox', { name: '模板标识' });
  await template.click();
  await template.fill('monthly');
  await page
    .locator('.ant-select-dropdown:visible')
    .getByText('monthly · v1', { exact: true })
    .click();
  await expect(modal.getByLabel('已发布版本')).toHaveValue('1');
  await modal.getByLabel('已审核签名').fill('本机测试');
  await modal.getByLabel('供应商模板编号').fill('SMS_1234');
  await button('保存映射').click();
  const mapping = page.getByRole('row').filter({ hasText: 'SMS_1234' });
  await expect(mapping).toContainText('monthly · v1');
  await expect(mapping).toContainText('本机测试');
  await mapping.getByRole('button', { name: '编辑映射' }).click();
  await modal.getByRole('switch').click();
  await button('保存映射').click();
  await expect(page.getByText('停用', { exact: true })).toBeVisible();
  await tab('公告管理');
  await button('发布公告').click();
  await modal.getByLabel('消息标题').fill('内部演练');
  await modal.getByLabel('消息正文').fill('请确认阅读记录。');
  await modal.getByText('需要接收人确认').click();
  await button('检查并发布').click();
  await button('确认发送').click();
  await expect(button('查看记录')).toBeVisible();
  await tab('收件箱');
  await button('内部演练').click();
  await expect(modal).toContainText('请确认阅读记录。');
  await button('确认已阅').click();
  await expect(page.getByText('已确认', { exact: true })).toBeVisible();
  await tab('公告管理');
  await expect(page.getByText(/已确认 1/)).toBeVisible();
  await page
    .getByRole('row')
    .filter({ hasText: '内部演练' })
    .getByRole('button', { name: /撤\s*回/ })
    .click();
  await page.locator('.ant-popconfirm').getByRole('button').last().click();
  await expect(page.getByText('已撤回', { exact: true })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 824 });
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    )
    .toBe(true);
  await tab('收件箱');
  await expect(page.getByText('内部演练', { exact: true })).toHaveCount(0);
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
