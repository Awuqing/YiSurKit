import { basePath } from './features/shared';
import { lazy, Suspense, useMemo } from 'react';
import type { ComponentType } from 'react';
import { Result, Spin } from 'antd';
import type { Session } from '../../sdk/typescript/src';
import type { Lang } from './system';
import { tr } from './system/feedback';

const Live = lazy(() => import('./modules/Live'));

interface Extension {
  lang: Lang;
  can: (permission: string) => boolean;
  request<T>(path: string, init: RequestInit): Promise<T>;
}

// 优先使用构建时发现的本地页面。未构建的本机模块仅渲染字段定义，菜单不能指定脚本 URL。
const pages = new Map(
  Object.entries(
    import.meta.glob<{ default: ComponentType<Extension> }>(
      './generated/*/index.tsx'
    )
  ).map(([path, load]) => {
    const name = path.split('/')[2];
    return [
      'generated.' + name,
      { View: lazy(load), route: '/v1/generated/' + name },
    ] as const;
  })
);

export function Generated({
  component,
  local,
  session,
  lang,
}: {
  component: string;
  local: boolean;
  session: Session;
  lang: Lang;
}) {
  const item = pages.get(component);
  const t = tr(lang);
  const name = /^generated\.([a-z][a-z0-9_]{0,39})$/.exec(component)?.[1];
  const route = item?.route || '/v1/generated/' + name;
  const token = session.csrfToken;
  // 关联选择只需要读取模块定义、列表、单条数据和创建子记录。
  // 目标必须出现在当前用户可见的生成模块中，其他模块的更新、删除等操作保持隔离。
  const grants = session.role.permissions;
  const targets = useMemo(() => {
    const allowed = new Map<string, boolean>();
    for (const menu of session.menus) {
      if (
        menu.enabled &&
        /^generated\.[a-z][a-z0-9_]{0,39}$/.test(menu.component) &&
        grants.includes(menu.component + '.read')
      ) {
        allowed.set(
          menu.component.slice('generated.'.length),
          grants.includes(menu.component + '.create')
        );
      }
    }
    return allowed;
  }, [grants, session.menus]);
  const request = useMemo<Extension['request']>(
    () => async (path, init) => {
      const url = new URL(path, location.origin);
      if (url.origin !== location.origin || !path.startsWith('/v1/generated/'))
        throw new Error('Invalid module route');
      if (url.pathname !== route && !url.pathname.startsWith(route + '/')) {
        const match =
          /^\/v1\/generated\/([a-z][a-z0-9_]{0,39})(?:\/(schema|[1-9]\d*))?$/.exec(
            url.pathname
          );
        if (
          !match ||
          !targets.has(match[1]) ||
          (init.method !== 'GET' &&
            !(init.method === 'POST' && !match[2] && targets.get(match[1])))
        )
          throw new Error('Invalid module route');
      }
      const headers = new Headers(init.headers);
      if (init.method !== 'GET') headers.set('X-CSRF-Token', token);
      url.pathname = basePath + url.pathname;
      const response = await fetch(url, {
        ...init,
        headers,
        credentials: 'same-origin',
        cache: 'no-store',
        redirect: 'error',
      });
      const data = await response.json();
      if (!response.ok)
        throw Object.assign(new Error(data.message), {
          status: response.status,
          code: data.code,
        });
      return data;
    },
    [route, token, targets]
  );
  const can = (p: string) => session.role.permissions.includes(p);
  if (!item) {
    if (local && name && can(component + '.read'))
      return (
        <Suspense fallback={<Spin />}>
          <Live
            key={name}
            name={name}
            request={request}
            can={can}
            lang={lang}
          />
        </Suspense>
      );
    return (
      <Result
        status="404"
        title={t('此页面尚未打包', 'Page is not in this build')}
      />
    );
  }
  const { View } = item;
  return (
    <Suspense fallback={<Spin />}>
      <View lang={lang} can={can} request={request} />
    </Suspense>
  );
}
