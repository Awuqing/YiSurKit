import { useEffect, useState } from 'react';
import { Button, Result, Spin } from 'antd';
import type { Spec } from '../../../sdk/typescript/src/generated';
import { columns, createClient, permissionsFor, type Column, type PageProps, type Row } from './client';
import { ResourcePage } from './Resource';

// 构建前使用受权限保护的字段定义。这里的控件全部来自本地，不加载外部脚本。
export default function Live({ name, request, lang, can }: PageProps & { name: string }) {
  const [loaded, setLoaded] = useState<{
    columns: Column[];
    relations: Spec['relations'];
    api: ReturnType<typeof createClient<Record<string, unknown>, Row>>;
  }>();
  const [failed, fail] = useState(false);
  const [retry, refresh] = useState(0);
  const en = lang === 'en-US';
  useEffect(() => {
    const controller = new AbortController();
    const route = '/v1/generated/' + name;
    const { signal } = controller;
    fail(false);
    setLoaded(undefined);
    request<Spec>(route + '/schema', { method: 'GET', signal })
      .then((spec) => {
        if (signal.aborted) return;
        if (spec.name !== name) throw new Error('invalid_module');
        const fields = columns(spec);
        setLoaded({
          columns: fields,
          relations: spec.relations,
          api: createClient<Record<string, unknown>, Row>(request, route, fields),
        });
      })
      .catch(() => {
        if (!signal.aborted) fail(true);
      });
    return () => controller.abort();
  }, [name, request, retry]);

  if (failed)
    return (
      <Result
        title={en ? 'Page unavailable' : '页面暂不可用'}
        extra={<Button onClick={() => refresh(retry + 1)}>{en ? 'Retry' : '重试'}</Button>}
      />
    );
  if (!loaded) return <Spin />;
  return <ResourcePage {...loaded} permissions={permissionsFor(name)} lang={lang} can={can} />;
}
