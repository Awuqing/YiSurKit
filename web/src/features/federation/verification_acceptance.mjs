import assert from 'node:assert/strict';
import { chromium, expect } from '@playwright/test';
import { pathToFileURL } from 'node:url';

const origin = process.argv[2];
assert.match(origin, /^http:\/\/(127\.0\.0\.1|\[::1\]):\d+$/);
if (process.env.YISURKIT_FACTORS_TEST_SDK) {
  const { Client, APIError } = await import(
    pathToFileURL(process.env.YISURKIT_FACTORS_TEST_SDK).href
  );
  const browser = new Client(origin);
  const phone = '13881000233';
  const ticket = await browser.challenge({ phone });
  const actor = await browser.login({
    phone,
    challengeId: ticket.challengeId,
    code: ticket.localCode,
  });
  const initial = await browser.accessToken();
  let rotations = 0;
  const guarded = new Client(
    origin,
    async (url, init) => {
      assert.equal(new URL(url).origin, origin);
      assert.equal(init.credentials, 'omit');
      if (new URL(url).pathname === '/v1/auth/refresh') {
        assert.equal(new Headers(init.headers).has('Authorization'), false);
        rotations++;
      }
      return fetch(url, init);
    },
    undefined,
    { ...initial, expiresAt: Math.floor(Date.now() / 1000) + 2 },
  );
  const requests = await Promise.all([
    guarded.session(),
    guarded.session(),
    guarded.session(),
  ]);
  assert(requests.every((s) => s.user.id === actor.user.id));
  assert.equal(rotations, 1);
  await browser.revokeTokens();
  await assert.rejects(
    guarded.session(),
    (e) => e instanceof APIError && e.status === 401,
  );
  assert.equal(rotations, 1);
  const account = { account: 'sdk_factor', password: 'Local-SDK-2040' };
  await browser.setAccount(account);
  const setup = await browser.sendVerification({
    method: 'sms',
    purpose: 'setup',
    phone,
  });
  await browser.enableFactor({ otp: setup.localCode });
  const api = new Client(origin);
  await assert.rejects(
    api.accountLogin(account),
    (e) => e instanceof APIError && e.problem.code === 'otp_required',
  );
  assert.equal((await api.factorMethod()).method, 'sms');
  const challenge = await api.sendLoginFactor();
  assert.equal(
    (await api.accountLogin({ ...account, otp: challenge.localCode })).user.id,
    actor.user.id,
  );
  await api.logout();
}
const browser = await chromium.launch({
  channel: process.env.PLAYWRIGHT_CHANNEL,
});
try {
  for (const medium of ['email', 'sms']) {
    const context = await browser.newContext({
      locale: 'zh-CN',
      serviceWorkers: 'block',
      reducedMotion: 'reduce',
      viewport: { width: medium === 'email' ? 1280 : 390, height: 850 },
    });
    await context.route('**/*', (route) =>
      new URL(route.request().url()).origin === origin
        ? route.continue()
        : route.abort(),
    );
    const page = await context.newPage();
    page.setDefaultTimeout(6500);
    const errors = [];
    page.on('pageerror', () => errors.push('页面异常'));
    const btn = (text) =>
      page.getByRole('button', {
        name: new RegExp('^' + text.split('').join('\\s*') + '$'),
      });
    const signin = async () => {
      await page.getByText('账号登录', { exact: true }).click();
      await page.getByLabel('账号', { exact: true }).fill('local_' + medium);
      await page
        .getByLabel('密码', { exact: true })
        .fill('Verification-Example-2040');
      await btn('登录').click();
    };
    const security = async () => {
      await btn('账号菜单').click();
      await page.getByText('个人中心', { exact: true }).click();
      await page.getByText('登录安全', { exact: true }).click();
    };
    await page.goto(origin);
    await signin();
    await security();
    if (medium === 'sms')
      await page.getByLabel('已验证手机号').fill('13881000231');
    await btn('获取复核验证码').click();
    await btn('确认复核').click();
    await expect(btn('获取绑定验证码')).toBeVisible();
    if (medium === 'sms')
      await page.getByLabel('已验证手机号').fill('13881000231');
    await btn('获取绑定验证码').click();
    await expect(page.getByLabel('一次性恢复码')).toBeVisible();
    await btn('启用二次验证').click();
    await btn('确认操作').click();
    await expect(btn('获取停用验证码')).toBeVisible();
    await page.keyboard.press('Escape');
    await btn('账号菜单').click();
    await page.getByText('退出登录', { exact: true }).click();
    await signin();
    await btn(
      medium === 'email' ? '发送邮箱二次验证码' : '发送短信二次验证码',
    ).click();
    await expect(page.getByLabel('二次验证码或恢复码')).toHaveValue(/^\d{6}$/);
    await btn('登录').click();
    await security();
    await btn('获取停用验证码').click();
    await btn('停用二次验证').click();
    await btn('确认操作').click();
    await expect(btn('设置验证器')).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      )
      .toBe(true);
    assert.deepEqual(errors, []);
    await context.close();
  }
} finally {
  await browser.close();
}
