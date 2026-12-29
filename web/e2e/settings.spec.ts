import { expect, test, type Page } from '@playwright/test';
import { withMode, login } from './isolated';

async function go(page: Page, path: string, title: string) {
  await page.evaluate((p) => {
    location.hash = '/' + p;
  }, path);
  await expect(
    page.getByRole('heading', { name: title, exact: true })
  ).toBeVisible();
}

test('JSON 参数、服务同步、首页、可关闭标签和列表偏好', async ({ page }) =>
  withMode(
    'single',
    async (origin) => {
      const errors: string[] = [];
      page.on('pageerror', (e) => errors.push(e.message));
      await page.goto(origin);
      await login(page);
      await go(page, 'settings', '参数设置');
      await page.getByRole('button', { name: '新增配置' }).click();
      const dialog = page.getByRole('dialog').last();
      await dialog.getByLabel('名称', { exact: true }).fill('report_options');
      await dialog.getByLabel('值类型', { exact: true }).click();
      await page
        .locator('.ant-select-dropdown:visible')
        .getByText('JSON', { exact: true })
        .click();
      await dialog
        .getByLabel('配置值', { exact: true })
        .fill('{"enabled":true,"views":["detail"]}');
      await dialog.getByRole('button', { name: /保\s*存/ }).click();
      await expect(
        page.getByText('report_options', { exact: true })
      ).toBeVisible();
      await go(page, 'controls', '站点设置');
      await page.getByRole('tab', { name: '生效状态' }).click();
      await expect(page.getByText('已同步', { exact: true })).toBeVisible();
      await expect(page.getByText(/测试 · 配置版本 1/)).toBeVisible();
      await page.getByRole('button', { name: '账号菜单' }).click();
      await page.getByRole('menuitem', { name: '界面偏好' }).click();
      const choose = async (label: string, value: string) => {
        await dialog.getByLabel(label, { exact: true }).click();
        await page
          .locator('.ant-select-dropdown:visible')
          .getByText(value, { exact: true })
          .click();
      };
      await choose('登录首页', '角色与权限');
      await choose('内容宽度', '居中阅读');
      await dialog.getByLabel('保留标签页', { exact: true }).click();
      await choose('隐藏列表列', '用户编号');
      await page.keyboard.press('Escape');
      await dialog.getByRole('button', { name: /保\s*存/ }).click();
      await expect(page.locator('.kit-centered')).toBeVisible();
      await go(page, 'users', '用户管理');
      await expect(
        page.getByRole('columnheader', { name: '账号', exact: true })
      ).toBeVisible();
      await expect(
        page.getByRole('columnheader', { name: '用户编号' })
      ).toHaveCount(0);
      const tabs = page.getByRole('navigation', { name: '打开的页面' });
      await tabs.getByRole('button', { name: '关闭用户管理' }).click();
      await expect(
        page.getByRole('heading', { name: '站点设置' })
      ).toBeVisible();
      await expect(tabs).toHaveCount(0);
      await page.goto(origin);
      await page.reload();
      await expect(
        page.getByRole('heading', { name: '角色与权限', exact: true })
      ).toBeVisible();
      await expect(tabs.getByRole('link', { name: '站点设置' })).toBeVisible();
      await page.setViewportSize({ width: 390, height: 844 });
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth
          )
        )
        .toBe(true);
      expect(errors).toEqual([]);
    },
    { YISURKIT_ENVIRONMENT: 'test', YISURKIT_MODULES: 'controls' }
  ));
