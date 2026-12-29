import { expect, test } from '@playwright/test';
import { execFile } from 'node:child_process';
import { mkdtemp, readFile, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { promisify } from 'node:util';
import { withMode, login } from './isolated';
import { testEnvironment } from './environment';

const command = promisify(execFile);
test('精简项目选择插件、保存启动模块、重建并校验菜单权限', async ({
  page,
  context,
  browser,
}) => {
  test.setTimeout(140_000);
  const dir = await mkdtemp(resolve(tmpdir(), 'kit-plugin-'));
  const kit = process.env.YISURKIT_BIN || resolve('../server/bin/kit');
  const site = resolve(dir, 'sample'),
    server = resolve(site, 'server'),
    web = resolve(site, 'web');
  const binary = resolve(dir, process.platform === 'win32' ? 'kit.exe' : 'kit');
  const env = {
    ...testEnvironment(),
    GOWORK: 'off',
    GOPROXY: 'off',
    YISURKIT_MODULES: '',
  };
  const build = () =>
    command('go', ['build', '-mod=readonly', '-o', binary, './cmd/kit'], {
      cwd: server,
      env,
    });
  try {
    await command(
      kit,
      [
        'export',
        '-source',
        resolve('..'),
        '-out',
        site,
        '-preset',
        'system',
        '-module',
        'example.org/notes',
        '-modules',
        'gateway',
      ],
      { env }
    );
    await build();
    const preview = (await command(binary, ['modules'], { cwd: site, env }))
      .stdout;
    expect(preview).toContain('YISURKIT_MODULES=gateway');
    const args = ['plugin', '-key', 'work_notes', '-title', '工作便笺'];
    await withMode(
      'single',
      async (origin) => {
        await page.goto(origin);
        await login(page);
        await page.getByRole('button', { name: '账号菜单' }).click();
        await page.getByRole('menuitem', { name: '启动模块' }).click();
        await page.getByRole('button', { name: '新建插件' }).click();
        const panel = page.getByRole('dialog', { name: '新建插件' });
        await panel.getByLabel('插件名称').fill('工作便笺');
        await panel.getByLabel('插件标识').fill('work_notes');
        await panel.getByRole('button', { name: '预览文件' }).click();
        await expect(panel).toContainText(
          'web/src/plugins/work_notes/index.tsx'
        );
        await expect(panel).toContainText('work_notes.write');
        await panel.getByRole('button', { name: '确认生成' }).click();
        await expect(panel).toBeHidden();
        expect(
          await readFile(
            resolve(site, 'web/src/plugins/work_notes/index.tsx'),
            'utf8'
          )
        ).toContain('个人便笺');
      },
      { YISURKIT_MODULES: 'core' },
      { binary, web: resolve('dist'), project: site }
    );
    await expect(command(binary, args, { cwd: site, env })).rejects.toThrow(
      /已存在/
    );
    await build();
    const toggle = ['plugin', '-key', 'work_notes'];
    await command(binary, [...toggle, '-detach'], { cwd: site, env });
    await build();
    expect(
      (await command(binary, ['modules'], { cwd: site, env })).stdout
    ).not.toContain('work_notes');
    await command(binary, [...toggle, '-attach'], { cwd: site, env });
    await symlink(
      resolve('node_modules'),
      resolve(web, 'node_modules'),
      'junction'
    );
    await build();
    await command(
      process.platform === 'win32' ? 'npm.cmd' : 'npm',
      ['run', 'build'],
      { cwd: web, env }
    ).catch((err) => {
      throw new Error(
        [err.message, err.stdout, err.stderr].filter(Boolean).join('\n')
      );
    });
    const project = { binary, web: resolve(web, 'dist'), project: site };
    const config = resolve(server, 'internal/assembly/modules.txt');
    await withMode(
      'single',
      async (origin) => {
        await page.goto(origin);
        await login(page);
        const docs = origin + '/v1/docs/openapi.json';
        expect((await page.request.get(docs)).status()).toBe(404);
        await page.getByRole('button', { name: '账号菜单' }).click();
        await page.getByRole('menuitem', { name: '启动模块' }).click();
        const panel = page.getByRole('dialog', { name: '启动模块' });
        await expect(panel).toContainText('YISURKIT_MODULES=gateway');
        await panel.getByRole('button', { name: '当前配置' }).click();
        await expect(panel).toContainText('YISURKIT_MODULES=core');
        await panel.getByRole('checkbox', { name: '工作便笺' }).check();
        await panel.getByRole('checkbox', { name: '审计中心' }).check();
        await expect(
          panel.getByRole('checkbox', { name: '接口与追踪' })
        ).toBeDisabled();
        await expect(panel).toContainText(
          'YISURKIT_MODULES=auditplus,gateway,work_notes'
        );
        await panel.getByRole('button', { name: '保存为项目默认' }).click();
        await expect(panel).toBeHidden();
        expect(await readFile(config, 'utf8')).toBe(
          'auditplus,gateway,work_notes\n'
        );
        expect((await page.request.get(docs)).status()).toBe(404);
      },
      { YISURKIT_MODULES: 'core' },
      project
    );
    await build();
    await withMode(
      'single',
      async (origin) => {
        await page.goto(origin);
        await login(page);
        const path = '/v1/plugins/work_notes/note';
        const result = await page.request.get(origin + '/v1/docs/openapi.json');
        const paths = (await result.json()).paths;
        expect(paths[path]).toHaveProperty('get');
        expect(paths[path]).toHaveProperty('put');
        await page.goto(origin + '/#/plugins/work_notes');
        const field = page.getByLabel('个人便笺');
        await expect(field).toHaveValue('');
        const old = await context.newPage();
        await old.goto(page.url());
        await expect(old.getByLabel('个人便笺')).toHaveValue('');
        await field.fill('第一版');
        await page.getByRole('button', { name: '保存', exact: true }).click();
        await expect(page.getByText('已保存', { exact: true })).toBeVisible();
        await old.getByLabel('个人便笺').fill('同时编辑');
        await old.getByRole('button', { name: '保存', exact: true }).click();
        await expect(old.getByText(/内容已变更/)).toBeVisible();
        await old
          .getByRole('button', { name: '重新加载', exact: true })
          .click();
        await expect(old.getByLabel('个人便笺')).toHaveValue('第一版');
        await old.close();
        const other = await browser.newPage({ locale: 'zh-CN' });
        try {
          await other.goto(origin);
          await other.getByLabel('手机号', { exact: true }).fill('19900000002');
          await other
            .getByRole('button', { name: '获取验证码', exact: true })
            .click();
          await expect(other.getByRole('status')).toHaveText(
            '测试验证码已填入'
          );
          await other
            .getByRole('button', { name: '登录', exact: true })
            .click();
          await expect(other.locator('header')).toBeVisible();
          await expect(
            other.getByText('工作便笺', { exact: true })
          ).toHaveCount(0);
          expect((await other.request.get(origin + path)).status()).toBe(403);
          await other.getByRole('button', { name: '账号菜单' }).click();
          await expect(
            other.getByRole('menuitem', { name: '个人中心' })
          ).toBeVisible();
          await expect(
            other.getByRole('menuitem', { name: '启动模块' })
          ).toHaveCount(0);
        } finally {
          await other.close();
        }
      },
      { YISURKIT_MODULES: '' },
      project
    );
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
