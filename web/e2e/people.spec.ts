import { expect, test, type Page } from '@playwright/test';
import { login, withMode } from './isolated';

async function visit(page: Page, path: string) {
  await page.evaluate((v) => {
    location.hash = '/' + v;
  }, path);
}

test('头像、账号资料、调岗记录和角色影响范围', async ({ page }) =>
  withMode(
    'single',
    async (origin) => {
      await page.goto(origin);
      await login(page);
      const dialog = page.getByRole('dialog').last();
      await page.getByRole('button', { name: '账号菜单' }).click();
      await page.getByRole('menuitem', { name: '个人中心' }).click();
      await expect(
        dialog.getByRole('button', { name: '更换头像' })
      ).toBeEnabled();
      await dialog.getByLabel('头像图片').setInputFiles({
        name: 'test.png',
        mimeType: 'image/png',
        buffer: Buffer.from(
          'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
          'base64'
        ),
      });
      await expect(page.getByAltText('我的头像')).toBeVisible();
      await page.reload();
      await expect(page.getByAltText('我的头像')).toBeVisible();
      const { csrfToken } = await (
        await page.request.get(origin + '/v1/session')
      ).json();
      const headers = { 'X-CSRF-Token': csrfToken };
      expect(
        (
          await page.request.put(origin + '/v1/roles/support', {
            headers,
            data: {
              name: '服务人员',
              permissions: [],
              scope: 'self',
              revision: 0,
            },
          })
        ).ok()
      ).toBeTruthy();
      expect(
        (
          await page.request.post(origin + '/v1/users', {
            headers: { ...headers, 'Idempotency-Key': 'people-role-e2e-0001' },
            data: {
              name: '小王',
              phone: '19900000004',
              role: 'user',
              unit: 'root',
            },
          })
        ).ok()
      ).toBeTruthy();
      await page.reload();
      await page
        .getByRole('row')
        .filter({ hasText: '小王' })
        .getByRole('button', { name: '编辑权限' })
        .click();
      await dialog.getByLabel('用户名称', { exact: true }).fill('王同事');
      await dialog
        .getByLabel('邮箱', { exact: true })
        .fill('service@example.invalid');
      const role = () =>
        page
          .locator('.ant-select-dropdown:visible')
          .getByText('服务人员', { exact: true });
      await dialog.getByLabel('角色', { exact: true }).click();
      await role().click();
      await dialog.getByRole('button', { name: '保存修改' }).click();
      await expect(page.getByText('王同事', { exact: true })).toBeVisible();
      await visit(page, 'organization');
      await page.getByRole('tab', { name: '调岗记录' }).click();
      await expect(
        page
          .getByRole('row')
          .filter({ hasText: '王同事' })
          .filter({ hasText: '服务人员' })
      ).toBeVisible();
      await visit(page, 'grants');
      await page.getByRole('tab', { name: '角色影响范围' }).click();
      await page.getByLabel('要核对的角色').click();
      await role().click();
      await expect(page.getByText('关联在用账号 1')).toBeVisible();
      await expect(page.getByRole('cell', { name: '王同事' })).toBeVisible();
    },
    { YISURKIT_MODULES: 'organization' }
  ));

test('临时权限自动生效并在到期后关闭已打开的页面', async ({ page, browser }) =>
  withMode(
    'single',
    async (origin) => {
      await page.goto(origin);
      await login(page);
      const { csrfToken } = await (
        await page.request.get(origin + '/v1/session')
      ).json();
      const headers = { 'X-CSRF-Token': csrfToken };
      expect(
        (
          await page.request.put(origin + '/v1/roles/temp_read', {
            headers,
            data: {
              name: '短期查阅',
              scope: 'all',
              permissions: ['users.read'],
              revision: 0,
            },
          })
        ).ok()
      ).toBeTruthy();
      const other = await browser.newPage({ locale: 'zh-CN' });
      try {
        await other.goto(origin);
        await other.getByLabel('手机号', { exact: true }).fill('19900000004');
        await other
          .getByRole('button', { name: '获取验证码', exact: true })
          .click();
        await expect(other.getByRole('status')).toHaveText('测试验证码已填入');
        await other.getByRole('button', { name: '登录', exact: true }).click();
        await expect(other.locator('header')).toBeVisible();
        const { user } = await (
          await other.request.get(origin + '/v1/session')
        ).json();
        await visit(other, 'users');
        const restricted = other.getByText('该页面不可用');
        await expect(restricted).toBeVisible();
        const start = Math.floor(Date.now() / 1000) + 2;
        const grant = await page.request.post(origin + '/v1/access/grants', {
          headers,
          data: {
            subject: 'user',
            subjectId: user.id,
            role: 'temp_read',
            reason: '临时协助',
            starts: start,
            ends: start + 7,
          },
        });
        expect(grant.ok()).toBeTruthy();
        await expect(
          other.getByRole('heading', { name: '用户管理', exact: true })
        ).toBeVisible({ timeout: 7500 });
        await expect(
          other.getByRole('columnheader', { name: '账号', exact: true })
        ).toBeVisible();
        await expect(restricted).toBeVisible({ timeout: 13000 });
        await expect(
          other.getByRole('columnheader', { name: '账号', exact: true })
        ).toHaveCount(0);
        expect((await other.request.get(origin + '/v1/users')).status()).toBe(
          403
        );
      } finally {
        await other.close();
      }
    },
    { YISURKIT_MODULES: 'organization,messages' }
  ));

test('按文件授权、只读下载与撤销', async ({ page, browser }) =>
  withMode(
    'single',
    async (origin) => {
      await page.goto(origin);
      await login(page);
      const { csrfToken } = await (
        await page.request.get(origin + '/v1/session')
      ).json();
      const headers = { 'X-CSRF-Token': csrfToken };
      const raw = Buffer.from('documents').toString('base64');
      const file = await page.request.post(origin + '/v1/files', {
        headers,
        data: { name: '发货清单.txt', data: raw },
      });
      expect(file.ok()).toBeTruthy();
      const { id } = await file.json();
      expect(
        (
          await page.request.post(origin + '/v1/users', {
            headers: { ...headers, 'Idempotency-Key': 'people-files-e2e-0001' },
            data: {
              name: '小周',
              phone: '19900000006',
              role: 'user',
              unit: 'root',
            },
          })
        ).ok()
      ).toBeTruthy();
      const member = await browser.newPage({ locale: 'zh-CN' });
      try {
        await member.goto(origin);
        await member.getByLabel('手机号', { exact: true }).fill('19900000006');
        await member
          .getByRole('button', { name: '获取验证码', exact: true })
          .click();
        await expect(member.getByRole('status')).toHaveText('测试验证码已填入');
        await member.getByRole('button', { name: '登录', exact: true }).click();
        await expect(member.locator('header')).toBeVisible();
        const read = () => member.request.get(origin + '/v1/files/' + id);
        expect((await read()).status()).toBe(404);
        await visit(page, 'grants');
        await page.getByRole('tab', { name: '资源授权' }).click();
        await page.getByRole('button', { name: '新增资源授权' }).click();
        const dialog = page.getByRole('dialog').last();
        const choose = async (label: string, name: string) => {
          await dialog.getByLabel(label, { exact: true }).click();
          await page
            .locator('.ant-select-dropdown:visible')
            .getByText(name)
            .click();
        };
        await choose('选择文件', '发货清单.txt');
        await choose('选择用户', '小周');
        await dialog.getByLabel('授权原因', { exact: true }).fill('核对发货');
        await dialog.getByRole('button', { name: '确认授权' }).click();
        const row = page.getByRole('row').filter({ hasText: '核对发货' });
        await expect(row).toContainText('小周');
        expect(await (await read()).json()).toMatchObject({
          file: { id, canDelete: false },
          data: raw,
        });
        await row.getByRole('button', { name: /撤\s*销/ }).click();
        await page
          .locator('.ant-popconfirm')
          .getByRole('button', { name: /确\s*定/ })
          .click();
        await expect(row).toHaveCount(0);
        expect((await read()).status()).toBe(404);
      } finally {
        await member.close();
      }
    },
    { YISURKIT_MODULES: 'organization,oxs' }
  ));
