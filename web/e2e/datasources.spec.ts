import { test, expect } from '@playwright/test';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdtemp, rm } from 'node:fs/promises';
import { resolve } from 'node:path';
import { tmpdir } from 'node:os';
import { withMode, login } from './isolated';
import { testEnvironment } from './environment';

test('数据源只展示当前驱动，按部署清单选择字段并预览', async ({ page }) => {
  test.setTimeout(120_000);
  const dir = await mkdtemp(resolve(tmpdir(), 'kit-source-'));
  const path = resolve(dir, 'kit.db');
  try {
    await promisify(execFile)(
      'go',
      ['run', '-mod=readonly', '../web/e2e/seed.go', dir],
      {
        cwd: resolve('../server'),
        env: {
          ...testEnvironment(),
          YISURKIT_GENERATOR_FIXTURE: '1',
          YISURKIT_SQL_DRIVER: 'sqlite',
          YISURKIT_SQL_DSN: '',
          YISURKIT_SQL_REQUIRE_EMPTY: '0',
        },
      }
    );
    await withMode(
      'single',
      async (origin) => {
        await page.goto(origin);
        await login(page);
        const listing = page.waitForResponse(
          (r) =>
            r.url() === origin + '/v1/datasources' &&
            r.request().method() === 'GET'
        );
        await page.evaluate(() => {
          location.hash = '/datasources';
        });
        const catalog = await (await listing).json();
        expect(catalog.drivers.map((v: { key: string }) => v.key)).toEqual(
          expect.arrayContaining(['sqlite', 'mysql', 'postgres'])
        );
        expect(JSON.stringify(catalog)).not.toContain(path);
        await page.getByRole('button', { name: '添加数据源' }).click();
        const dialog = page.getByRole('dialog');
        await dialog.getByPlaceholder('sales').fill('inventory');
        await dialog.getByPlaceholder('如 销售资料').fill('图书库');
        await dialog.getByRole('combobox', { name: '数据库类型' }).click();
        const dropdown = page.locator('.ant-select-dropdown:visible');
        await expect(
          dropdown.locator('.ant-select-item-option-content')
        ).toHaveText(catalog.drivers.map((v: { title: string }) => v.title));
        await dropdown.getByText('SQLite', { exact: true }).click();
        await dialog.getByRole('button', { name: '测试连接' }).click();
        await expect(dialog.getByRole('status')).toContainText(
          'books · book_name, stock'
        );
        await expect(dialog).not.toContainText('notes');
        await dialog.getByRole('button', { name: '保存数据源' }).click();
        await expect(dialog).toBeHidden();
        await page.getByRole('button', { name: '新建数据集' }).click();
        await dialog.getByPlaceholder('products').fill('products');
        await dialog.getByPlaceholder('如 商品明细').fill('书目');
        await dialog.getByRole('combobox', { name: '允许的表' }).click();
        await dropdown
          .locator('.ant-select-item-option-content')
          .filter({ hasText: /^books$/ })
          .click();
        await dialog
          .getByRole('checkbox', { name: 'book_name', exact: true })
          .check();
        await dialog.getByRole('button', { name: '保存数据集' }).click();
        await expect(dialog).toBeHidden();
        const preview = page.waitForResponse(
          (r) => r.url() === origin + '/v1/datasources/sets/products/preview'
        );
        await page.getByRole('button', { name: '预览数据' }).click();
        await expect(dialog).toContainText('旧书');
        const result = await (await preview).json();
        expect(result.rows[0].values).toEqual(['旧书']);
        expect(JSON.stringify(result)).not.toContain('原表有记录');
        await page.keyboard.press('Escape');
        await expect(dialog).toBeHidden();
        await page.getByRole('tab', { name: '查询趋势' }).click();
        await expect(
          page.getByRole('img', { name: '查询次数趋势' })
        ).toBeVisible();
        await expect(
          page.getByText('查询次数 1', { exact: true })
        ).toBeVisible();
        await page.getByLabel('查询周期').click();
        await dropdown
          .locator('.ant-select-item-option-content')
          .getByText('近 30 天', { exact: true })
          .click();
        await expect(
          page.getByText('查询次数 1', { exact: true })
        ).toBeVisible();
        await page.getByRole('tab', { name: '数据集', exact: true }).click();
        await page
          .getByRole('row')
          .filter({ hasText: '书目' })
          .getByRole('button', { name: /编\s*辑/ })
          .click();
        await dialog.getByLabel('book_name 显示方式').click();
        await dropdown.getByText('全部遮盖', { exact: true }).click();
        await expect(dialog.getByLabel('book_name 筛选')).toBeDisabled();
        await dialog.getByRole('button', { name: '保存数据集' }).click();
        await expect(dialog).toBeHidden();
        const masked = page.waitForResponse(
          (r) => r.url() === origin + '/v1/datasources/sets/products/preview'
        );
        await page.getByRole('button', { name: '预览数据' }).click();
        await expect(dialog).toContainText('***');
        expect(await (await masked).text()).not.toContain('旧书');
        await page.keyboard.press('Escape');
        await expect(dialog).toBeHidden();
        await page.getByRole('tab', { name: '编号规则' }).click();
        await page.getByRole('button', { name: '新增规则' }).click();
        await dialog.getByLabel('规则名称', { exact: true }).fill('收货单');
        await dialog.getByLabel('规则标识', { exact: true }).fill('shipment');
        await dialog.getByLabel('固定前缀', { exact: true }).fill('SH-');
        await dialog.getByRole('button', { name: /保\s*存/ }).click();
        const row = page.getByRole('row').filter({ hasText: '收货单' });
        await expect(row).toContainText('SH-00001');
        await row.getByRole('button', { name: '分配编号' }).click();
        await page
          .locator('.ant-popconfirm')
          .getByRole('button', { name: /确\s*定/ })
          .click();
        await expect(page.getByRole('status')).toContainText('SH-00001');
        await expect(
          page.getByRole('button', { name: '分配编号' })
        ).toBeEnabled();
        await row.getByRole('button', { name: /编\s*辑/ }).click();
        await expect(
          dialog.getByLabel('固定前缀', { exact: true })
        ).toBeDisabled();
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
        YISURKIT_MODULES: 'datasources',
        YISURKIT_SOURCE_INVENTORY_DRIVER: 'sqlite',
        YISURKIT_SOURCE_INVENTORY_DSN: path,
        YISURKIT_SOURCE_INVENTORY_TABLES: 'books:book_name,stock',
      }
    );
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
