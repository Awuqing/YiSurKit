/** 专用于 new Client(origin, mtlsTransport(origin, options)) 的 Node.js 双向 TLS 传输。 */
export declare function mtlsTransport(
  origin: string,
  options: { ca?: string | Uint8Array; cert: string | Uint8Array; key: string | Uint8Array }
): typeof fetch;
