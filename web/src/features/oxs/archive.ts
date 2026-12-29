import type { Client, OxsAsset } from '../../../../sdk/typescript/src';
import { content, maxSize } from './transfer';

const crcTable = Uint32Array.from({ length: 256 }, (_, v) => {
  for (let i = 0; i < 8; i++) v = (v >>> 1) ^ (v & 1 ? 0xedb88320 : 0);
  return v;
});
function crc32(bytes: Uint8Array) {
  let v = -1;
  for (const c of bytes) v = (v >>> 8) ^ crcTable[(v ^ c) & 255];
  return (v ^ -1) >>> 0;
}

// 已知完整文件的大小，因此标准 ZIP 本地头不需要额外的数据描述符。
export async function archive(client: Client, items: OxsAsset[]) {
  if (!items.length || items.length > 100 || items.reduce((n, a) => n + a.file.size, 0) > maxSize)
    throw new Error('invalid_size');
  const files: BlobPart[] = [],
    directory: BlobPart[] = [];
  let offset = 0,
    central = 0;
  for (const [index, item] of items.entries()) {
    const bytes = await content(client, item);
    const crc = crc32(new Uint8Array(await bytes.arrayBuffer()));
    const name = new TextEncoder().encode(
      String(index + 1).padStart(3, '0') + '-' + item.file.name.replace(/[\\/:*?"<>|]/g, '_'),
    );
    let data = bytes;
    try {
      const compressed = await new Response(
        bytes.stream().pipeThrough(new CompressionStream('deflate-raw')),
      ).blob();
      if (compressed.size < bytes.size) data = compressed;
    } catch {
      /* 旧浏览器使用 STORE 模式。 */
    }
    const date = new Date(item.file.createdAt * 1000);
    const shared = new DataView(new ArrayBuffer(26));
    shared.setUint16(0, 20, true);
    shared.setUint16(2, 0x0800, true);
    shared.setUint16(4, data === bytes ? 0 : 8, true);
    shared.setUint16(
      6,
      (date.getHours() << 11) + (date.getMinutes() << 5) + (date.getSeconds() >> 1),
      true,
    );
    shared.setUint16(
      8,
      ((date.getFullYear() - 1980) << 9) + ((date.getMonth() + 1) << 5) + date.getDate(),
      true,
    );
    shared.setUint32(10, crc, true);
    shared.setUint32(14, data.size, true);
    shared.setUint32(18, bytes.size, true);
    shared.setUint16(22, name.byteLength, true);
    const local = new Uint8Array(30);
    local.set([0x50, 0x4b, 0x03, 0x04]);
    local.set(new Uint8Array(shared.buffer), 4);
    files.push(local, name, data);
    const record = new Uint8Array(46);
    record.set([0x50, 0x4b, 0x01, 0x02, 20, 0]);
    record.set(new Uint8Array(shared.buffer), 6);
    new DataView(record.buffer).setUint32(42, offset, true);
    directory.push(record, name);
    offset += local.length + name.length + data.size;
    central += record.length + name.length;
  }
  const end = new DataView(new ArrayBuffer(22));
  end.setUint32(0, 0x06054b50, true);
  end.setUint16(8, items.length, true);
  end.setUint16(10, items.length, true);
  end.setUint32(12, central, true);
  end.setUint32(16, offset, true);
  return new Blob([...files, ...directory, end.buffer], { type: 'application/zip' });
}
