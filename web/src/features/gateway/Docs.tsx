import { Alert, Button, Segmented, Spin } from 'antd';
import { useEffect, useRef, useState } from 'react';
import scriptURL from 'swagger-ui-dist/swagger-ui-bundle.js?url';
import cssURL from 'swagger-ui-dist/swagger-ui.css?url';
import { basePath } from '../shared';
import { tr } from '../../system/shared';
import type { Lang } from '../../system';

const path = basePath + '/v1/docs/openapi.json';
type SwaggerWindow = Window & {
  SwaggerUIBundle?: (opts: Record<string, unknown>) => unknown;
};
let ready: Promise<void> | undefined;
function load() {
  if (!ready)
    ready = new Promise<void>((resolve, reject) => {
      const script = document.createElement('script');
      script.src = scriptURL;
      script.onload = () => resolve();
      script.onerror = () => {
        ready = undefined;
        reject(new Error('Swagger UI'));
      };
      document.head.appendChild(script);
    });
  return ready;
}
const queries = [
  '/v1/health',
  '/v1/monitor',
  '/v1/users',
  '/v1/units',
  '/v1/articles',
];
const currentHost = location.origin + basePath;
type QueryRequest = { method: string; url: string };

// 文档来自运行中的本服务。仅允许显式列出的查询，沿用浏览器登录态。
function readOnly(req: QueryRequest) {
  const target = new URL(req.url, currentHost + '/');
  if (
    req.method.toUpperCase() !== 'GET' ||
    target.origin !== location.origin ||
    target.username ||
    target.password ||
    target.hash ||
    !queries.some((path) => basePath + path === target.pathname)
  ) {
    throw new Error('Unsupported query');
  }
  return {
    ...req,
    url: target.href,
    method: 'GET',
    body: undefined,
    redirect: 'error',
    credentials: 'same-origin',
    headers: { Accept: 'application/json' },
  };
}

export default function Docs({ lang }: { lang: Lang }) {
  const t = tr(lang);
  const [mode, change] = useState('docs');
  return (
    <>
      <div className="yk-toolbar">
        <Segmented
          value={mode}
          onChange={change}
          options={[
            { label: t('完整文档', 'Reference'), value: 'docs' },
            { label: t('查询调试', 'Try queries'), value: 'try' },
          ]}
        />
        <Button href={path} download="openapi.json" className="yk-end">
          {t('下载 OpenAPI', 'Download OpenAPI')}
        </Button>
      </div>
      <Reference lang={lang} debug={mode === 'try'} key={mode} />
    </>
  );
}

function Reference({ lang, debug }: { lang: Lang; debug: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  const [status, set] = useState('loading');
  const t = tr(lang);
  useEffect(() => {
    const node = ref.current;
    if (!node) return;
    const ctrl = new AbortController();
    const style = document.createElement('link');
    style.rel = 'stylesheet';
    style.href = cssURL;
    document.head.appendChild(style);
    Promise.all([
      load(),
      fetch(path, {
        cache: 'no-store',
        redirect: 'error',
        signal: ctrl.signal,
      }).then(async (r) => {
        if (!r.ok) throw new Error();
        return r.json();
      }),
    ])
      .then(([, spec]) => {
        if (ctrl.signal.aborted) return;
        const Swagger = (window as SwaggerWindow).SwaggerUIBundle;
        if (!Swagger) throw new Error();
        if (debug) {
          spec.servers = [{ url: currentHost }];
          delete spec.security;
          delete spec.components.securitySchemes;
          const paths: Record<string, unknown> = {};
          for (const path of queries) {
            const get = spec.paths[path]?.get;
            if (!get || get['x-disabled']) continue;
            delete get.security;
            paths[path] = { get };
          }
          spec.paths = paths;
        }
        Swagger({
          domNode: node,
          spec,
          validatorUrl: null,
          supportedSubmitMethods: debug ? ['get'] : [],
          requestInterceptor: debug
            ? readOnly
            : () => {
                throw new Error('Read-only reference');
              },
          deepLinking: false,
          docExpansion: debug ? 'list' : 'none',
          displayRequestDuration: true,
          defaultModelsExpandDepth: -1,
          filter: true,
          queryConfigEnabled: false,
        });
        set('ok');
      })
      .catch(() => {
        if (!ctrl.signal.aborted) set('error');
      });
    return () => {
      ctrl.abort();
      style.remove();
      node.replaceChildren();
    };
  }, [debug]);
  return (
    <>
      {status === 'loading' && <Spin />}
      {status === 'error' && (
        <Alert
          type="error"
          title={t('文档加载失败', 'Could not load documentation')}
        />
      )}
      <div ref={ref} className="yk-docs" />
    </>
  );
}
