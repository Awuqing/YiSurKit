import type { AccessPair, Problem, Session } from './generated.js';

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
  readonly basePath: string;
  #csrf = '';
  #cookie = '';
  #factor = '';
  #verification = '';
  #bearer?: string;
  #pair?: AccessPair;
  #rotation?: Promise<void>;
  #invalid = false;

  constructor(
    origin: string,
    private readonly fetcher: typeof fetch = globalThis.fetch.bind(globalThis),
    private readonly host?: HostSession,
    bearer?: string | AccessPair,
    private readonly onRotate?: (pair: Readonly<AccessPair>) => void
  ) {
    if (bearer !== undefined) {
      const token = typeof bearer === 'string' ? bearer : bearer?.accessToken;
      if (
        host ||
        typeof token !== 'string' ||
        !token ||
        token.length > 8192 ||
        /[\s,]/.test(token)
      )
        throw new TypeError('请单独使用有效的访问凭据');
      if (typeof bearer !== 'string') this.#pair = this.#validatePair(bearer);
      this.#bearer = token;
    }
    const url = new URL(origin);
    const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
    if (
      url.username ||
      url.password ||
      url.search ||
      url.hash ||
      (url.pathname !== '/' &&
        (host || !/^\/t\/[a-z][a-z0-9_]{1,39}\/?$/.test(url.pathname))) ||
      (url.protocol !== 'https:' && !(local && url.protocol === 'http:'))
    ) {
      throw new TypeError('服务地址需为 HTTPS 站点或本机 HTTP 站点');
    }
    if (
      host &&
      (!/^\/[\w-]+(?:\/[\w-]+)*$/.test(host.prefix) ||
        (typeof location !== 'undefined' && location.origin !== url.origin))
    ) {
      throw new TypeError('系统模块必须挂载到同源路径');
    }
    this.origin = url.origin;
    this.basePath = url.pathname.replace(/\/$/, '');
  }

  #validatePair(pair: AccessPair): AccessPair {
    if (
      !pair ||
      typeof pair.accessToken !== 'string' ||
      !/^[\w.-]{1,8192}$/.test(pair.accessToken) ||
      typeof pair.refreshToken !== 'string' ||
      !/^[\w-]{43}$/.test(pair.refreshToken) ||
      !Number.isSafeInteger(pair.expiresAt) ||
      !Number.isSafeInteger(pair.refreshExpiresAt) ||
      pair.expiresAt <= 0 ||
      pair.refreshExpiresAt < pair.expiresAt
    )
      throw new TypeError('访问凭据格式无效');
    return { ...pair };
  }

  // 旧的刷新凭据只能使用一次。并发请求等待同一次轮换，不重放业务写操作。
  async #rotate(pair: AccessPair): Promise<void> {
    try {
      if (pair.refreshExpiresAt <= Math.floor(Date.now() / 1000))
        throw new APIError(401, {
          code: 'unauthorized',
          message: '请重新登录',
          requestId: '',
        });
      const response = await this.fetcher(
        new URL(this.basePath + '/v1/auth/refresh', this.origin),
        {
          method: 'POST',
          headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
          },
          body: JSON.stringify({ refreshToken: pair.refreshToken }),
          credentials: 'omit',
          cache: 'no-store',
          redirect: 'error',
          signal: AbortSignal.timeout(20000),
        }
      );
      const data = await response.json();
      if (!response.ok) throw new APIError(response.status, data as Problem);
      const next = this.#validatePair(data as AccessPair);
      if (
        next.refreshToken === pair.refreshToken ||
        next.expiresAt <= Math.floor(Date.now() / 1000)
      )
        throw new TypeError('服务端未签发有效的新凭据');
      this.#pair = next;
      this.#bearer = next.accessToken;
      this.onRotate?.(Object.freeze({ ...next }));
    } catch (error) {
      // 超时也可能已经完成轮换，禁止重用旧凭据或回退到浏览器会话。
      this.#pair = undefined;
      this.#bearer = undefined;
      this.#invalid = true;
      throw error;
    }
  }

  /** 插件路径相对该模块，例如 /notes/42。查询参数单独传入 input。 */
  plugin<T>(
    name: string,
    method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE',
    path: string,
    input?: unknown
  ): Promise<T> {
    if (
      !/^[a-z][a-z0-9_-]{0,62}$/.test(name) ||
      !['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(method) ||
      path.length > 2048 ||
      !path.startsWith('/') ||
      path
        .slice(1)
        .split('/')
        .some((v) => v === '.' || v === '..' || !/^[a-zA-Z0-9_.-]+$/.test(v))
    )
      throw new TypeError('插件名称、操作或路径无效');
    return this.request<T>(method, '/v1/plugins/' + name + path, [], input);
  }

  protected async request<T>(
    method: string,
    template: string,
    args: string[],
    input?: unknown,
    key?: string
  ): Promise<T> {
    let cursor = 0;
    const path = template.replace(/\{\w+\}/g, () => {
      const value = args[cursor++];
      if (
        !value ||
        !/^[a-zA-Z0-9_.-]+$/.test(value) ||
        value === '.' ||
        value === '..'
      ) {
        throw new TypeError('路径参数无效');
      }
      return value;
    });
    const url = new URL(
      this.host
        ? path.replace(/^\/v1\//, this.host.prefix + '/')
        : this.basePath + path,
      this.origin
    );
    const headers = new Headers({ Accept: 'application/json' });
    if (this.#invalid)
      throw new APIError(401, {
        code: 'unauthorized',
        message: '请重新登录',
        requestId: '',
      });
    if (this.#pair) {
      if (path === '/v1/auth/refresh')
        throw new TypeError('自动续期客户端不接受手动刷新');
      const now = Math.floor(Date.now() / 1000);
      if (
        this.#rotation ||
        this.#pair.expiresAt <= now ||
        (this.#pair.expiresAt <= now + 60 &&
          this.#pair.expiresAt < this.#pair.refreshExpiresAt)
      ) {
        this.#rotation ??= this.#rotate(this.#pair).finally(() => {
          this.#rotation = undefined;
        });
        await this.#rotation;
      }
    }
    if (this.#bearer) headers.set('Authorization', 'Bearer ' + this.#bearer);
    else {
      const cookies = [
        this.#cookie,
        path === '/v1/auth/confirm' ? this.#factor : '',
        /^\/v1\/(?:auth|session)\//.test(path) ? this.#verification : '',
      ].filter(Boolean);
      if (cookies.length) headers.set('Cookie', cookies.join('; '));
    }
    if (key) headers.set('Idempotency-Key', key);
    const csrf = this.host ? this.host.csrf() : this.#csrf;
    if (method !== 'GET' && csrf) headers.set('X-CSRF-Token', csrf);
    let body: string | undefined;
    if (method === 'GET' && input) {
      for (const [name, value] of Object.entries(input)) {
        if (value !== undefined && value !== null)
          url.searchParams.set(name, String(value));
      }
    } else if (input !== undefined) {
      headers.set('Content-Type', 'application/json');
      body = JSON.stringify(input);
    }
    const response = await this.fetcher(url, {
      method,
      headers,
      body,
      credentials: this.#bearer ? 'omit' : 'include',
      cache: 'no-store',
      redirect: 'error',
      signal: AbortSignal.timeout(20000),
    });
    const result: unknown = await response.json();
    const name = this.basePath
      ? 'kit_' + this.basePath.slice(3) + '_session'
      : 'kit_session';
    if (!this.host && !this.#bearer) {
      const cookie = response.headers
        .get('set-cookie')
        ?.match(
          new RegExp(
            '(?:^|,\\s*)(' + name + '_verification=[\\w-]{0,2048})(?:;|$)'
          )
        )?.[1];
      if (cookie) this.#verification = cookie.endsWith('=') ? '' : cookie;
    }
    if (!this.host && !this.#bearer && path === '/v1/auth/directory/sessions') {
      // 浏览器由 HttpOnly Cookie 管理。Node 仅将短期票据发往二次验证接口。
      this.#factor =
        response.status === 403 && (result as Problem).code === 'otp_required'
          ? response.headers
              .get('set-cookie')
              ?.match(
                new RegExp('(?:^|,\\s*)(' + name + '_factor=[\\w-]{43})(?:;|$)')
              )?.[1] ?? ''
          : '';
    }
    if (!response.ok) throw new APIError(response.status, result as Problem);
    if (
      !this.host &&
      !this.#bearer &&
      (path === '/v1/auth/sessions' ||
        path === '/v1/auth/accounts' ||
        path === '/v1/auth/email/sessions' ||
        path === '/v1/auth/directory/sessions' ||
        path === '/v1/auth/register' ||
        path === '/v1/auth/recover' ||
        path === '/v1/session' ||
        path === '/v1/auth/confirm' ||
        path === '/v1/session/renew')
    ) {
      this.#factor = '';
      const cookie = response.headers
        .get('set-cookie')
        ?.match(new RegExp('(?:^|,\\s*)(' + name + '=[\\w-]+)'));
      if (cookie?.[1]) this.#cookie = cookie[1];
      if ((result as Session).csrfToken)
        this.#csrf = (result as Session).csrfToken;
      if (method === 'DELETE')
        this.#csrf = this.#cookie = this.#verification = '';
    }
    return result as T;
  }
}
