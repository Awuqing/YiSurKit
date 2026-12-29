import { lazy, Suspense, type ComponentType, useCallback } from 'react';
import { Result, Spin } from 'antd';
import { APIError } from '../../../sdk/typescript/src';
import { basePath, type FeatureProps } from './shared';
import { tr } from '../system/feedback';
import './shared.css';

const pages = new Map(
  Object.entries(
    import.meta.glob<{ default: ComponentType<FeatureProps> }>('./*/index.tsx')
  ).map(([path, load]) => [path.split('/')[1], lazy(load)] as const)
);
for (const [path, load] of Object.entries(
  import.meta.glob<{ default: ComponentType<FeatureProps> }>(
    '../plugins/*/index.tsx'
  )
)) {
  pages.set('plugin.' + path.split('/')[2], lazy(load));
}
const roots: Record<string, string> = {
  oxs_media: 'oxs',
  grants: 'organization',
  traces: 'gateway',
};

export function Feature(props: Omit<FeatureProps, 'call'>) {
  const { session, lang, page } = props;
  const View = pages.get(roots[page] || page);
  const call: FeatureProps['call'] = useCallback(
    async (path: string, body?: unknown, method?: string) => {
      const url = new URL(path, location.origin);
      if (url.origin !== location.origin || !url.pathname.startsWith('/v1/'))
        throw new Error('Invalid API path');
      url.pathname = basePath + url.pathname;
      const headers = new Headers({ Accept: 'application/json' });
      const verb = method ?? (body === undefined ? 'GET' : 'POST');
      if (verb !== 'GET') headers.set('X-CSRF-Token', session.csrfToken);
      if (body !== undefined) headers.set('Content-Type', 'application/json');
      const res = await fetch(url, {
        method: verb,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        credentials: 'same-origin',
        redirect: 'error',
        cache: 'no-store',
        signal: AbortSignal.timeout(30000),
      });
      const data = await res.json();
      if (!res.ok) throw new APIError(res.status, data);
      return data;
    },
    [session.csrfToken]
  );
  if (!View)
    return (
      <Result
        status="404"
        title={tr(lang)('未安装此页面', 'Page not installed')}
      />
    );
  return (
    <div className="yk-page">
      <Suspense fallback={<Spin />}>
        <View key={page} {...props} call={call} />
      </Suspense>
    </div>
  );
}
