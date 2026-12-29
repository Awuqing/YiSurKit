import { expect, test } from '@playwright/test';
import { login, withMode } from './isolated';

test('按保留规则预览、归档工单并查看历史', async ({ page }) =>
  withMode(
    'single',
    async (origin) => {
      const errors: string[] = [];
      page.on('pageerror', (e) => errors.push(e.message));
      await page.goto(origin);
      await login(page);
      const { csrfToken } = await (
        await page.request.get(origin + '/v1/session')
      ).json();
      const headers = { 'X-CSRF-Token': csrfToken };
      const submit = await page.request.post(origin + '/v1/tickets', {
        headers,
        data: {
          subject: '核对资料',
          body: '客户问题',
          category: '咨询',
          priority: 1,
        },
      });
      expect(submit.ok()).toBeTruthy();
      const { id, revision } = await submit.json();
      const close = await page.request.put(origin + '/v1/tickets/' + id, {
        headers,
        data: { action: 'close', revision },
      });
      expect(close.ok()).toBeTruthy();
      await page.evaluate(() => {
        location.hash = '/recycle';
      });
      await page.getByRole('tab', { name: '保留规则' }).click();
      const rule = page.getByRole('row').filter({ hasText: '已关闭工单' });
      await rule.getByRole('button', { name: '设置规则' }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByLabel('状态变更后等待天数').fill('0');
      await dialog.getByLabel('归档副本保留天数').fill('7');
      await dialog.getByRole('button', { name: '保存规则' }).click();
      await expect(dialog).toBeHidden();
      await expect(rule).toContainText('7 天');
      await page.getByRole('tab', { name: '业务归档' }).click();
      await page.getByRole('button', { name: '新增归档' }).click();
      await dialog.getByRole('button', { name: '查看范围' }).click();
      await expect(dialog).toContainText('核对资料');
      await dialog.getByRole('button', { name: /确认归档.*1/ }).click();
      await expect(dialog).toBeHidden();
      await page
        .getByRole('row')
        .filter({ hasText: '核对资料' })
        .getByRole('button', { name: '查看归档' })
        .click();
      await dialog.locator('summary').filter({ hasText: '创建' }).click();
      await expect(dialog.getByText('客户问题', { exact: true })).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(dialog).toBeHidden();
      await page.setViewportSize({ width: 390, height: 844 });
      await expect(
        page.getByRole('button', { name: '查看归档' })
      ).toBeVisible();
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth
          )
        )
        .toBe(true);
      expect(errors).toEqual([]);
    },
    { YISURKIT_MODULES: 'recycle,tickets,articles' }
  ));
