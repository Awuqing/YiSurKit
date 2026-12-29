import { request } from 'node:https';

/** 仅供 SDK 的 Node 服务端传输层使用。限制目标站点，拒绝重定向和未认证的服务器。 */
export function mtlsTransport(origin, { ca, cert, key }) {
  const site = new URL(origin);
  if (site.protocol !== 'https:' || site.username || site.password || !cert || !key) {
    throw new TypeError('需要 HTTPS 地址和客户端证书');
  }
  return async (url, init) => {
    if (!(url instanceof URL) || url.origin !== site.origin || url.username || url.password) {
      throw new TypeError('系统服务地址不匹配');
    }
    return new Promise((resolve, reject) => {
      const req = request(
        url,
        {
          agent: false,
          ca,
          cert,
          key,
          rejectUnauthorized: true,
          minVersion: 'TLSv1.3',
          method: init.method,
          signal: init.signal,
          headers: Object.fromEntries(init.headers),
        },
        (response) => {
          const chunks = [];
          let size = 0;
          response.on('error', reject);
          response.on('data', (part) => {
            size += part.length;
            if (size > 16 * 1024 * 1024) {
              response.destroy(new Error('服务响应超过大小限制'));
            } else {
              chunks.push(part);
            }
          });
          response.on('end', () => {
            const status = response.statusCode;
            if (!status || (status >= 300 && status < 400)) {
              reject(new Error('系统服务状态异常'));
              return;
            }
            const headers = new Headers();
            for (const [key, value] of Object.entries(response.headers)) {
              if (typeof value === 'string') headers.set(key, value);
              else for (const item of value ?? []) headers.append(key, item);
            }
            resolve(new Response(Buffer.concat(chunks), { status, headers }));
          });
        },
      );
      req.on('error', reject);
      req.end(init.body);
    });
  };
}
