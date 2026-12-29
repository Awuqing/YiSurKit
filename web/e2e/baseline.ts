import { execFile } from 'node:child_process';
import { mkdtemp, readFile, readdir, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { promisify } from 'node:util';
import { testEnvironment } from './environment';

const command = promisify(execFile);

// 接入原表的应用启动时要求真实业务结构。框架验收只用空库和演示表，
// 不能为此让应用跳过表检查，也不能在验收库中预建项目的私有业务表。
export default async function baseline() {
  const entries = await readdir('../server/cmd/kit');
  const plugins = await readdir('../server/internal/assembly');
  if (
    !entries.some((file) => /^kit_generated_.*_module\.go$/.test(file)) &&
    !plugins.some((file) => file.endsWith('.go') && file !== 'assembly.go')
  )
    return;

  const root = await mkdtemp(resolve(tmpdir(), 'kit-baseline-'));
  const clean = () => rm(root, { recursive: true, force: true });
  const site = resolve(root, 'site');
  const server = resolve(site, 'server');
  const web = resolve(site, 'web');
  const binary = resolve(
    root,
    process.platform === 'win32' ? 'kit.exe' : 'kit'
  );
  const env = { ...testEnvironment(), GOWORK: 'off', GOPROXY: 'off' };
  try {
    const name = (await readFile('../server/go.mod', 'utf8')).split(/\s+/)[1];
    const kit = process.env.YISURKIT_BIN || resolve('../server/bin/kit');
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
        name,
        '-modules',
        'all',
      ],
      { env }
    );
    await symlink(
      resolve('node_modules'),
      resolve(web, 'node_modules'),
      'junction'
    );
    await command('go', ['build', '-mod=readonly', '-o', binary, './cmd/kit'], {
      cwd: server,
      env,
    });
    await command(
      process.execPath,
      [resolve('node_modules/vite/bin/vite.js'), 'build'],
      { cwd: web, env }
    );
    process.env.YISURKIT_BIN = binary;
    process.env.YISURKIT_TEST_WEB = resolve(web, 'dist');
    return clean;
  } catch (error) {
    await clean();
    throw error;
  }
}
