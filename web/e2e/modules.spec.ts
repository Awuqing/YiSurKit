import { expect, test } from '@playwright/test';
import { login, withMode } from './isolated';

test('按产品套餐装配，核对受限入口和变更记录', async ({ page }) => {
  const offer = { product: '仓储', edition: '企业版', plan: '年度' };
  const bundle = {
    ...offer,
    modules: ['tickets', 'gateway'],
    byRole: ['tickets'],
  };
  await withMode(
    'single',
    async (origin) => {
      await page.goto(origin);
      await login(page);
      await page.evaluate(() => {
        location.hash = '/gateway';
      });
      await page.getByRole('tab', { name: '功能模块' }).click();
      await expect(page.getByText('仓储 · 企业版 · 年度')).toBeVisible();
      const row = page.getByRole('row').filter({ hasText: '工单管理' });
      await expect(row).toContainText('按角色开放');
      await expect(
        page.getByRole('row').filter({ hasText: '文章内容' })
      ).toContainText('未授权');
      expect((await page.request.get(origin + '/v1/articles')).status()).toBe(
        404
      );
      await page.getByRole('button', { name: '变更记录' }).click();
      const panel = page.getByRole('dialog');
      await expect(
        panel.getByRole('row').filter({ hasText: '工单管理' })
      ).toContainText('安装');
      await panel.getByLabel('选择模块').fill('工单');
      await page
        .locator('.ant-select-dropdown:visible')
        .getByText('工单管理', { exact: true })
        .click();
      await expect(
        panel.getByRole('row').filter({ hasText: '接口与追踪' })
      ).toHaveCount(0);
      await expect(
        panel.getByRole('row').filter({ hasText: '工单管理' })
      ).toContainText('安装');
      await panel.getByRole('button', { name: '关闭' }).click();
      await expect(panel).toBeHidden();
      await expect(row).toBeVisible();
      await page.getByRole('button', { name: '生成启动配置' }).click();
      await panel.getByRole('button', { name: '全选' }).click();
      await expect(
        panel.getByRole('checkbox', { name: /文章内容/ })
      ).toBeDisabled();
      await expect(
        panel.getByRole('checkbox', { name: /文章内容/ })
      ).not.toBeChecked();
      await expect(
        panel.getByRole('checkbox', { name: '工单管理' })
      ).toBeChecked();
      await page.keyboard.press('Escape');
      await page.setViewportSize({ width: 390, height: 844 });
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth
          )
        )
        .toBe(true);
    },
    {
      YISURKIT_MODULES: 'all',
      YISURKIT_MODULE_ACCESS: JSON.stringify({ ...offer, bundles: [bundle] }),
    }
  );
});
