import assert from 'node:assert/strict';
import { chromium, expect } from '@playwright/test';
const origin = process.argv[2];
assert.match(origin, /^http:\/\/(127\.0\.0\.1|\[::1\]):\d+$/);
const browser = await chromium.launch({
  channel: process.env.PLAYWRIGHT_CHANNEL,
});
const errors = [];
const button = (page, name) =>
  page.getByRole('button', {
    name: new RegExp('^' + name.split('').join('\\s*') + '$'),
  });
const login = async (phone) => {
  const context = await browser.newContext({
    locale: 'zh-CN',
    reducedMotion: 'reduce',
    serviceWorkers: 'block',
  });
  await context.route('**/*', (r) =>
    new URL(r.request().url()).origin === origin ? r.continue() : r.abort(),
  );
  const page = await context.newPage();
  page.on('pageerror', () => errors.push('页面异常'));
  page.setDefaultTimeout(7000);
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill(phone);
  await button(page, '获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button(page, '登录').click();
  await expect(page.locator('header')).toBeVisible();
  await page.goto(origin + '/#/workflow');
  return page;
};
try {
  const owner = await login('19900000001');
  const modal = owner.getByRole('dialog');
  await owner.getByRole('tab', { name: '流程设计' }).click();
  await button(owner, '新建流程').click();
  await modal.getByLabel('流程标识').fill('expense');
  await modal.getByLabel('流程名称').fill('例行审批');
  await button(owner, '添加条件分支').click();
  await expect(
    modal.locator('svg[aria-label="流程节点连接图"] rect'),
  ).toHaveCount(4);
  await modal.getByRole('switch').click();
  await button(owner, '保存流程').click();
  await expect(owner.getByText('使用中', { exact: true })).toBeVisible();
  const applicant = await login('13912129271');
  await button(applicant, '发起申请').click();
  const form = applicant.getByRole('dialog');
  await form.getByLabel('申请主题').fill('办公用品');
  await form.getByLabel('申请分类').fill('采购');
  await form.getByLabel('金额（分，无金额填 0）').fill('12500');
  await button(applicant, '提交申请').click();
  await expect(applicant.getByText('审批中', { exact: true })).toBeVisible();
  await owner.getByRole('tab', { name: '我的待办' }).click();
  for (const step of ['初审', '条件符合时审批']) {
    await expect(owner.getByText(step, { exact: true })).toBeVisible();
    await button(owner, '处理审批').click();
    await button(owner, '通过').click();
    await button(owner, '确认通过').click();
    await expect(modal).toHaveCount(0);
  }
  await expect(button(owner, '处理审批')).toHaveCount(0);
  await button(applicant, '刷新').click();
  await expect(applicant.getByText('已通过', { exact: true })).toBeVisible();
  await applicant.setViewportSize({ width: 390, height: 824 });
  await applicant.goto(origin + '/#/messages');
  await button(applicant, '申请已通过').click();
  await applicant.getByRole('link', { name: '打开关联页面' }).click();
  await expect(applicant).toHaveURL(/#\/workflow\?id=[\w-]{22}$/);
  await expect(form).toContainText('条件分支');
  await expect
    .poll(() =>
      applicant.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    )
    .toBe(true);
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
