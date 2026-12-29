import type { Problem, Session } from './generated.js';

/** 宿主只暴露挂载路径与动态读取的 CSRF，浏览器凭据由同源 Cookie 管理。 */
export interface HostSession {
  prefix: string;
  csrf(): string;
}

export class APIError extends Error {
  constructor(readonly status: number, readonly problem: Problem) {
    super(problem.message);
    this.name = 'APIError';
  }
}

export function newKey(): string {
  return crypto.randomUUID();
}

/** 浏览器使用同源 HttpOnly Cookie，Node 客户端仅在当前对象中保存会话。 */
export abstract class Transport {
  readonly origin: string;
  #csrf = '';
  #cookie = '';

  constructor(
    origin: string,
    private readonly fetcher: typeof fetch = globalThis.fetch.bind(globalThis),
    private readonly host?: HostSession,
  ) {
    const url = new URL(origin);
    const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
    if (
      url.username ||
      url.password ||
      url.search ||
      url.hash ||
      url.pathname !== '/' ||
      (url.protocol !== 'https:' && !(local && url.protocol === 'http:'))
    ) {
      throw new TypeError('服务地址需为 HTTPS 站点或本机 HTTP 站点');
    }
    if (host && (!/^\/[\w-]+(?:\/[\w-]+)*$/.test(host.prefix) ||
      (typeof location !== 'undefined' && location.origin !== url.origin))) {
      throw new TypeError('系统模块必须挂载到同源路径');
    }
    this.origin = url.origin;
  }

  protected async request<T>(
    method: string,
    template: string,
    args: string[],
    input?: unknown,
    key?: string,
  ): Promise<T> {
    let cursor = 0;
    const path = template.replace(/\{\w+\}/g, () => {
      const value = args[cursor++];
      if (!value || !/^[a-zA-Z0-9_.-]+$/.test(value) || value === '.' || value === '..') {
        throw new TypeError('路径参数无效');
      }
      return value;
    });
    const url = new URL(this.host ? path.replace(/^\/v1\//, this.host.prefix + '/') : path, this.origin);
    const headers = new Headers({ Accept: 'application/json' });
    if (this.#cookie) headers.set('Cookie', this.#cookie);
    if (key) headers.set('Idempotency-Key', key);
    const csrf = this.host ? this.host.csrf() : this.#csrf;
    if (method !== 'GET' && csrf) headers.set('X-CSRF-Token', csrf);
    let body: string | undefined;
    if (method === 'GET' && input) {
      for (const [name, value] of Object.entries(input)) {
        if (value !== undefined && value !== null) url.searchParams.set(name, String(value));
      }
    } else if (input !== undefined) {
      headers.set('Content-Type', 'application/json');
      body = JSON.stringify(input);
    }
    const response = await this.fetcher(url, {
      method,
      headers,
      body,
      credentials: 'include',
      cache: 'no-store',
      redirect: 'error',
      signal: AbortSignal.timeout(20000),
    });
    const result: unknown = await response.json();
    if (!response.ok) throw new APIError(response.status, result as Problem);
    if (!this.host && (path === '/v1/auth/sessions' || path === '/v1/auth/accounts' || path === '/v1/session')) {
      const cookie = response.headers.get('set-cookie')?.match(/^kit_session=[\w-]+/);
      if (cookie) this.#cookie = cookie[0];
      this.#csrf = (result as Session).csrfToken;
      if (method === 'DELETE') this.#csrf = this.#cookie = '';
    }
    return result as T;
  }
}
