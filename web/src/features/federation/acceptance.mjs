import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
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
const page = await context.newPage();
page.setDefaultTimeout(7000);
const callback = 'https://consumer.example/callback';
const button = (text) =>
  page.getByRole('button', {
    name: new RegExp('^' + text.split('').join('\\s*') + '$'),
  });
const security = async () => {
  await button('账号菜单').click();
  await page.getByText('个人中心', { exact: true }).click();
  await page.getByText('登录安全', { exact: true }).click();
};
const errors = [];
page.on('pageerror', () => errors.push('页面异常'));
await context.route('**/*', async (route) => {
  const url = new URL(route.request().url());
  if (url.origin === origin) return route.continue();
  if (
    url.origin === 'https://github.com' &&
    url.pathname === '/login/oauth/authorize'
  ) {
    const back = new URL(url.searchParams.get('redirect_uri'));
    assert.equal(back.origin, origin);
    assert.equal(url.searchParams.get('code_challenge_method'), 'S256');
    back.searchParams.set('code', 'simulated');
    back.searchParams.set('state', url.searchParams.get('state'));
    return route.fulfill({ status: 302, headers: { Location: back.href } });
  }
  if (url.origin + url.pathname === callback)
    return route.fulfill({ body: 'complete' });
  return route.abort();
});
try {
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await button('获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button('登录').click();
  await security();
  await button('绑定').click();
  await expect(page.getByText('第三方账号绑定成功')).toBeVisible();
  await page.goto(origin + '/#/federation');
  await page.getByText('安全策略', { exact: true }).click();
  await page
    .getByLabel('管理员允许来源', { exact: true })
    .fill('127.0.0.0/8\n::1');
  await page.getByLabel('管理员拒绝来源', { exact: true }).fill('192.0.2.1');
  await button('保存策略').click();
  await expect(page.getByText('登录策略已更新')).toBeVisible();
  await page.getByText('密码账号', { exact: true }).click();
  await expect(page.getByText('browser_guard')).toBeVisible();
  await button('强制改密').click();
  await button('确认改密').click();
  await expect(page.getByText('待改密', { exact: true })).toBeVisible();
  await page.getByText('授权应用', { exact: true }).click();
  await button('注册应用').click();
  const modal = page.getByRole('dialog');
  await modal.getByLabel('应用名称').fill('示例报表');
  await modal.getByLabel('回调地址').fill(callback);
  await button('保存').click();
  await expect(modal.getByText('保存应用凭据')).toBeVisible();
  const [client, secret] = await modal
    .locator('input')
    .evaluateAll((nodes) => nodes.map((n) => n.value));
  await button('已安全保存').click();
  const verifier = randomBytes(32).toString('base64url');
  const state = randomBytes(24).toString('hex');
  const params = new URLSearchParams({
    response_type: 'code',
    client_id: client,
    scope: 'profile',
    state,
    redirect_uri: callback,
    code_challenge_method: 'S256',
    code_challenge: createHash('sha256').update(verifier).digest('base64url'),
  });
  await page.goto(origin + '/v1/oauth/authorize?' + params.toString());
  await expect(modal).toContainText('示例报表');
  await button('允许').click();
  await page.waitForURL((url) => url.origin + url.pathname === callback);
  const response = new URL(page.url()).searchParams;
  assert.equal(response.get('state'), state);
  const exchanged = await fetch(origin + '/v1/oauth/token', {
    method: 'POST',
    headers: {
      Authorization:
        'Basic ' + Buffer.from(client + ':' + secret).toString('base64'),
    },
    body: new URLSearchParams({
      grant_type: 'authorization_code',
      code: response.get('code'),
      redirect_uri: callback,
      code_verifier: verifier,
    }),
  });
  assert.equal(exchanged.status, 200);
  const access = (await exchanged.json()).access_token;
  const profile = () =>
    fetch(origin + '/v1/oauth/userinfo', {
      headers: { Authorization: 'Bearer ' + access },
    });
  assert.equal((await profile()).status, 200);
  await page.goto(origin);
  await button('账号菜单').click();
  await page.getByText('退出登录', { exact: true }).click();
  await expect(button('GitHub')).toBeVisible();
  assert.equal((await profile()).status, 401);
  await button('GitHub').click();
  await expect(page.locator('header')).toBeVisible();
  await security();
  await expect(button('解绑')).toBeDisabled();
  await expect(modal).toContainText('当前');
  await page.setViewportSize({ width: 390, height: 850 });
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    )
    .toBe(true);
  await page.goto(origin);
  await button('账号菜单').click();
  await page.getByText('退出登录', { exact: true }).click();
  await button('注册账号').click();
  await modal.getByText('邮箱', { exact: true }).click();
  await modal.getByLabel('邮箱地址').fill('browser@example.com');
  await modal.getByRole('button', { name: '获取验证码' }).click();
  await expect(modal.getByRole('status')).toHaveText('测试验证码已填入');
  await modal.getByLabel('登录账号').fill('web_mail');
  await modal.getByLabel('新密码').fill('Local-Example-2028');
  await button('注册并登录').click();
  await security();
  await expect(modal).toContainText('browser@example.com');
  await button('信任此浏览器').click();
  await expect(button('撤销信任')).toBeEnabled();
  await button('设置验证器').click();
  await expect(modal.getByLabel('验证器密钥')).toBeVisible();
  await expect(modal.getByLabel('一次性恢复码')).toBeVisible();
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
