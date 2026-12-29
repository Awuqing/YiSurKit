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
  const request = useMemo<Extension['request']>(
    () => async (path, init) => {
      const url = new URL(path, location.origin);
      if (
        url.origin !== location.origin ||
        (url.pathname !== route && !url.pathname.startsWith(route + '/'))
      )
        throw new Error('Invalid module route');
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
    [route, token]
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
