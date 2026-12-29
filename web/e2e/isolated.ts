import { expect, type Page } from '@playwright/test';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { createInterface } from 'node:readline';
import { resolve } from 'node:path';
import { tmpdir } from 'node:os';
import { mkdtemp, rm } from 'node:fs/promises';
import { testEnvironment } from './environment';

export async function withMode(
  mode: 'single' | 'platform',
  fn: (origin: string) => Promise<void>,
  extra: Record<string, string> = {},
  build?: { binary: string; web: string; project?: string }
) {
  const dir = await mkdtemp(resolve(tmpdir(), 'kit-modes-'));
  const server = spawn(
    build?.binary || process.env.YISURKIT_BIN || resolve('../server/bin/kit'),
    [
      'serve',
      '-local',
      ...(build?.project ? ['-project', build.project] : []),
      ...(mode === 'platform' ? ['-mode', 'platform'] : []),
      '-addr',
      '127.0.0.1:0',
      '-data',
      dir,
      '-web',
      build?.web || process.env.YISURKIT_TEST_WEB || resolve('dist'),
    ],
    {
      stdio: ['ignore', 'pipe', 'inherit'],
      env: {
        ...testEnvironment(),
        YISURKIT_SQL_DRIVER: 'sqlite',
        YISURKIT_SQL_DSN: '',
        YISURKIT_SQL_REQUIRE_EMPTY: '0',
        YISURKIT_MODE: '',
        YISURKIT_MODULES: 'all',
        YISURKIT_ADMIN_PHONE: '19900000001',
        ...extra,
      },
    }
  );
  const lines = createInterface({ input: server.stdout! });
  try {
    const [line] = await Promise.race([
      once(lines, 'line'),
      once(server, 'exit').then(() => {
        throw new Error('服务未启动');
      }),
    ]);
    const origin = line.replace(/^YiSurKit /, '');
    if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin))
      throw new Error('本机站点未启动');
    await fn(origin);
  } finally {
    lines.close();
    if (server.exitCode === null && server.signalCode === null) {
      const ended = once(server, 'exit');
      server.kill('SIGTERM');
      await ended;
    }
    await rm(dir, { force: true, recursive: true });
  }
}
export async function login(page: Page) {
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await page.getByRole('button', { name: '获取验证码', exact: true }).click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(
    page.getByRole('heading', { name: '用户管理', exact: true })
  ).toBeVisible();
}
