import type { Field, Spec } from '../../../sdk/typescript/src/generated';

export type Request = <T>(path: string, init: RequestInit) => Promise<T>;
export type LinkedData = { columns: { key: string; label: string }[]; rows: { values: string[] }[] };
export type Row = { id: number; revision: number };
export type Permissions = { read: string; create: string; update: string; remove: string };
export interface PageProps {
  request: Request;
  can(permission: string): boolean;
  lang?: 'zh-CN' | 'en-US';
}

export type Column = Field & { key: string };

export function columns(spec: Spec): Column[] {
  return spec.fields.map((field) => ({
    ...field,
    key: field.name.replace(/_([a-z])/g, (_, c: string) => c.toUpperCase()),
  }));
}

export function permissionsFor(name: string): Permissions {
  const prefix = 'generated.' + name + '.';
  return {
    read: prefix + 'read',
    create: prefix + 'create',
    update: prefix + 'update',
    remove: prefix + 'delete',
  };
}

function positive(value: number) {
  if (!Number.isSafeInteger(value) || value < 1) throw new RangeError('invalid id or revision');
  return String(value);
}

// 生成的类型化客户端和未重编译时的本机页面共用请求格式。只回传业务字段。
export function createClient<T extends object, R extends Row>(
  request: Request,
  route: string,
  fields: ReadonlyArray<{ key: string; kind: string }>,
) {
  function write(method: 'POST' | 'PUT', input: T): RequestInit {
    const body: Record<string, unknown> = {};
    for (const { key, kind } of fields) {
      const value = input[key as keyof T];
      body[key] = kind === 'date' && value === '' ? null : value;
    }
    return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
  }
  function item(id: number, revision?: number) {
    return route + '/' + positive(id) + (revision === undefined ? '' : '?revision=' + positive(revision));
  }
  return {
    request,
    list({ offset = 0, limit = 20, q = '' } = {}, signal?: AbortSignal) {
      const query = new URLSearchParams({ offset: String(offset), limit: String(limit) });
      if (q.trim()) query.set('q', q.trim());
      return request<{ items: R[]; total: number; references?: Record<string, string> }>(
        route + '?' + query,
        { method: 'GET', signal },
      );
    },
    schema: (signal?: AbortSignal) => request<Spec>(route + '/schema', { method: 'GET', signal }),
    related: (id: number, key: string, signal?: AbortSignal) =>
      request<LinkedData>(item(id) + '/related/' + encodeURIComponent(key), { method: 'GET', signal }),
    detail: (id: number, signal?: AbortSignal) => request<R>(item(id), { method: 'GET', signal }),
    create: (input: T) => request<R>(route, write('POST', input)),
    update: (id: number, revision: number, input: T) => request<R>(item(id, revision), write('PUT', input)),
    remove: (id: number, revision: number) =>
      request<Record<string, never>>(item(id, revision), { method: 'DELETE' }),
  };
}
