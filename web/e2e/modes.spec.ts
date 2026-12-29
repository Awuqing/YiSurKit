import { expect, test } from '@playwright/test';
import { withMode, login } from './isolated';

test('普通系统无租户开通功能', async ({ page }) =>
  withMode('single', async (origin) => {
    await page.goto(origin);
    await expect(page.getByText('切换工作区')).toHaveCount(0);
    await login(page);
    await expect(page.getByText('租户管理')).toHaveCount(0);
    for (const route of ['/v1/tenants', '/t/east/v1/session', '/t/east/'])
      expect((await page.request.get(origin + route)).status()).toBe(404);
    await page.getByRole('button', { name: '账号菜单' }).click();
    await expect(page.getByText('切换工作区')).toHaveCount(0);
  }));
test('平台开通租户，独立登录和冻结', async ({ page }) =>
  withMode('platform', async (origin) => {
    await page.goto(origin);
    await expect(page.getByText('切换工作区')).toBeVisible();
    await login(page);
    await page.getByRole('link', { name: '租户管理' }).click();
    await page.getByRole('button', { name: '开通租户' }).click();
    const editor = page.getByRole('dialog');
    await editor.getByLabel('租户名称').fill('独立组织');
    await editor.getByLabel('租户标识').fill('east');
    await editor.getByLabel('管理员手机号').fill('19900000001');
    await editor.getByRole('button', { name: '开通', exact: true }).click();
    await expect(editor).toHaveCount(0);
    const [child] = await Promise.all([
      page.waitForEvent('popup'),
      page.getByRole('link', { name: '进入', exact: true }).click(),
    ]);
    await expect(child).toHaveURL(origin + '/t/east/');
    await expect(child.getByText('独立组织', { exact: true })).toBeVisible();
    await login(child);
    await expect(child.getByText('租户管理')).toHaveCount(0);
    const platform = (
      await (await page.request.get(origin + '/v1/session')).json()
    ).user;
    const tenant = (
      await (await child.request.get(origin + '/t/east/v1/session')).json()
    ).user;
    expect(tenant.id).not.toEqual(platform.id);
    await page.getByRole('button', { name: '用量与备份' }).click();
    await page.getByRole('button', { name: '立即备份' }).click();
    await page
      .locator('.ant-popconfirm:visible button.ant-btn-primary')
      .click();
    await expect(
      editor.getByRole('button', { name: '恢复', exact: true })
    ).toBeDisabled();
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: '编辑授权' }).click();
    await editor.getByLabel('状态').click();
    await page
      .locator('.ant-select-item-option-content')
      .getByText('冻结', { exact: true })
      .or(
        page
          .locator('.ant-select-item-option-content')
          .filter({ hasText: '冻结' })
      )
      .first()
      .click();
    await editor.getByRole('button', { name: '保存' }).click();
    await expect(page.getByText('冻结', { exact: true }).first()).toBeVisible();
    await child.reload();
    await expect(child.getByText(/租户已停用/)).toBeVisible();
    await expect(child.getByRole('link', { name: '返回平台' })).toBeVisible();
    await child.close();
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.getByText('独立组织').first()).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth
      )
    ).toBe(true);
  }));
