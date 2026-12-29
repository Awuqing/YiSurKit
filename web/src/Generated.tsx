import { lazy, Suspense } from 'react';
import type { ComponentType } from 'react';
import { Result, Spin } from 'antd';
import type { Session } from '../../sdk/typescript/src';
import type { Lang } from './system';
import { tr } from './system/shared';

interface Extension {
  lang: Lang;
  can: (permission: string) => boolean;
  request<T>(path: string, init: RequestInit): Promise<T>;
}

// 只打包在编译时存在的本地模块。服务端菜单不能指定脚本 URL。
const pages = new Map(
  Object.entries(
    import.meta.glob<{ default: ComponentType<Extension> }>(
      './generated/*/index.tsx',
    ),
  ).map(([path, load]) => {
    const name = path.split('/')[2];
    return [
      'generated.' + name,
      { View: lazy(load), route: '/v1/generated/' + name },
    ] as const;
  }),
);

export function Generated({
  component,
  session,
  lang,
}: {
  component: string;
  session: Session;
  lang: Lang;
}) {
  const item = pages.get(component);
  const t = tr(lang);
  if (!item)
    return (
      <Result
        status="404"
        title={t('此页面尚未打包', 'Page is not in this build')}
      />
    );
  const { View, route } = item;
  const request: Extension['request'] = async (path, init) => {
    const url = new URL(path, location.origin);
    if (
      url.origin !== location.origin ||
      (url.pathname !== route && !url.pathname.startsWith(route + '/'))
    )
      throw new Error('Invalid module route');
    const headers = new Headers(init.headers);
    if (init.method !== 'GET') headers.set('X-CSRF-Token', session.csrfToken);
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
  };
  return (
    <Suspense fallback={<Spin />}>
      <View
        lang={lang}
        can={(p) => session.role.permissions.includes(p)}
        request={request}
      />
    </Suspense>
  );
}
