import { expect, test } from '@playwright/test';
import { login, withMode } from './isolated';

test('设置限额并核对请求次数、成功率与超限次数', async ({ page }) =>
  withMode(
    'single',
    async (origin) => {
      const errors: string[] = [];
      page.on('pageerror', (e) => errors.push(e.message));
      await page.goto(origin);
      await login(page);
      await page.evaluate(() => {
        location.hash = '/gateway';
      });
      await page.getByRole('tab', { name: '调用限额' }).click();
      await page.getByRole('button', { name: '新增限额' }).click();
      const form = page.getByRole('dialog').last();
      await form.getByLabel('接口', { exact: true }).fill('查看可见文件');
      await page
        .locator('.ant-select-dropdown:visible .ant-select-item-option-content')
        .getByText('查看可见文件')
        .click();
      await form.getByLabel('每日次数', { exact: true }).fill('1');
      await form.getByRole('button', { name: /保\s*存/ }).click();
      const row = page.getByRole('row').filter({ hasText: '查看可见文件' });
      await expect(row).toContainText('0 / 1');
      const get = () => page.request.get(origin + '/v1/files');
      expect((await get()).status()).toBe(200);
      expect((await get()).status()).toBe(429);
      await page.getByRole('button', { name: /刷\s*新/ }).click();
      await expect(row).toContainText('1 / 1');
      await page.getByRole('tab', { name: '用量统计' }).click();
      await expect(row).toContainText('50.0%');
      await expect(
        row.getByRole('cell', { name: '1', exact: true })
      ).toBeVisible();
      await page.setViewportSize({ width: 390, height: 844 });
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth
          )
        )
        .toBe(true);
      await page.setViewportSize({ width: 1280, height: 850 });
      await page.getByRole('tab', { name: '调用限额' }).click();
      await row.getByRole('button', { name: /调\s*整/ }).click();
      await form.getByLabel('每日次数', { exact: true }).fill('2');
      await form.getByRole('button', { name: /保\s*存/ }).click();
      await expect(row).toContainText('1 / 2');
      expect((await get()).status()).toBe(200);
      await row.getByRole('button', { name: /移\s*除/ }).click();
      await page
        .locator('.ant-popconfirm')
        .getByRole('button', { name: /确\s*定/ })
        .click();
      await expect(row).toHaveCount(0);
      expect((await get()).status()).toBe(200);
      expect(errors).toEqual([]);
    },
    { YISURKIT_MODULES: 'gateway' }
  ));
