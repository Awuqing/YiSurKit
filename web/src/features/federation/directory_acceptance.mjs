import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const [origin, issuer, mode] = process.argv.slice(2);
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
assert.match(issuer, /^https:\/\/127\.0\.0\.1:\d+$/);
const credentials = { account: 'reader', password: 'local-directory-example' };

if (mode === 'sdk') {
  const { Client, APIError } = await import(process.env.YISURKIT_DIRECTORY_TEST_SDK);
  const api = new Client(origin);
  await assert.rejects(
    api.directoryLogin(credentials),
    (err) => err instanceof APIError && err.problem.code === 'otp_required',
  );
  const me = await api.oAuthConfirm({ otp: readFileSync(0, 'utf8') });
  assert.equal(me.authMethod, 'oauth:ldap');
  await api.renewSession();
  await api.logout();
  const other = new Client(origin);
  assert.equal((await other.directoryLogin(credentials)).authMethod, 'oauth:ldap');
  await other.logout();
} else {
  const browser = await chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL });
  try {
    const context = await browser.newContext({
      locale: 'zh-CN',
      reducedMotion: 'reduce',
      serviceWorkers: 'block',
    });
    const page = await context.newPage();
    page.setDefaultTimeout(8000);
    const button = (name, root = page) =>
      root.getByRole('button', { name: new RegExp('^' + name.split('').join('\\s*') + '$') });
    const security = async () => {
      await button('账号菜单').click();
      await page.getByText('个人中心', { exact: true }).click();
      await page.getByText('登录安全', { exact: true }).click();
    };
    const signOut = async () => {
      await button('账号菜单').click();
      await page.getByText('退出登录', { exact: true }).click();
      await expect(button('企业目录')).toBeVisible();
    };
    const errors = [];
    page.on('pageerror', () => errors.push('页面异常'));
    await context.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      if (url.origin === origin) return route.continue();
      if (url.origin !== issuer || url.pathname !== '/authorize') return route.abort();
      const q = url.searchParams;
      const back = new URL(q.get('redirect_uri'));
      assert.equal(back.origin, origin);
      assert.equal(q.get('code_challenge_method'), 'S256');
      assert.equal(q.get('scope'), 'openid');
      back.searchParams.set('code', [q.get('code_challenge'), q.get('nonce'), 'valid'].join('.'));
      back.searchParams.set('state', q.get('state'));
      back.searchParams.set('iss', issuer);
      return route.fulfill({ status: 302, headers: { Location: back.href } });
    });
    const row = (label) => page.locator('.yk-toolbar').filter({ hasText: label });
    const directory = async (bind) => {
      const modal = page.getByRole('dialog').filter({ hasText: '目录密码' });
      await modal.getByLabel('目录账号').fill(credentials.account);
      await modal.getByLabel('目录密码').fill(credentials.password);
      await button(bind ? '确认绑定' : '确认登录', modal).click();
      await expect(modal).toHaveCount(0);
    };
    await page.goto(origin);
    await page.getByLabel('手机号', { exact: true }).fill('19900000001');
    await button('获取验证码').click();
    await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
    await button('登录').click();
    await security();
    await button('绑定', row('企业目录')).click();
    await directory(true);
    await expect(button('解绑', row('企业目录'))).toBeEnabled();
    await button('绑定', row('企业单点登录')).click();
    await expect(page.getByText('第三方账号绑定成功')).toBeVisible();
    await signOut();
    await button('企业单点登录').click();
    await security();
    await expect(button('解绑', row('企业目录'))).toBeDisabled();
    await page.goto(origin);
    await signOut();
    await page.setViewportSize({ width: 390, height: 850 });
    await button('企业目录').click();
    await expect(page.getByLabel('目录账号')).toBeVisible();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
    await directory(false);
    await expect(page.locator('header')).toBeVisible();
    await signOut();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}
