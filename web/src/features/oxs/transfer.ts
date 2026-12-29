import type { Client, OxsAsset } from '../../../../sdk/typescript/src';

const partSize = 512 * 1024;
export const maxSize = 128 * 1024 * 1024;
export type ProgressState = {
  name: string;
  done: number;
  size: number;
  rate: number;
  reused: boolean;
  id?: string;
};

export function encode(data: Uint8Array) {
  let output = '';
  for (let i = 0; i < data.length; i += 16384)
    output += String.fromCharCode(...data.subarray(i, i + 16384));
  return btoa(output);
}
export async function checksum(data: ArrayBuffer) {
  const raw = await crypto.subtle.digest('SHA-256', data);
  return Array.from(new Uint8Array(raw), (n) => n.toString(16).padStart(2, '0')).join('');
}
export async function send(
  client: Client,
  file: File,
  folder: string,
  category: string,
  replace: OxsAsset | undefined,
  stop: () => boolean,
  update: (v: ProgressState) => void,
  ticket?: string,
  temporary = false,
) {
  const size = file.size;
  if (!size || size > maxSize) throw new Error('invalid_size');
  update({ name: file.name, size, done: 0, rate: 0, reused: false });
  const buffer = await file.arrayBuffer();
  const digest = await checksum(buffer);
  if (stop()) return false;
  const session = await client.oxsBegin({
    ticket,
    module: temporary ? 'temporary' : undefined,
    sample: encode(new Uint8Array(buffer, 0, Math.min(size, 512))),
    name: file.name,
    size,
    digest,
    folder,
    category,
    replace: replace?.file.id,
    revision: replace?.revision,
  });
  const { id, parts, reused } = session;
  const count = Math.ceil(size / partSize);
  const pending = Array.from({ length: count }, (_, i) => i).filter((i) => !parts.includes(i));
  const previous = reused
    ? size
    : parts.reduce((sum, i) => sum + Math.min(partSize, size - i * partSize), 0);
  let transferred = 0;
  const start = performance.now();
  function notify() {
    const rate = (transferred * 1000) / Math.max(1, performance.now() - start);
    update({ id, name: file.name, size, done: previous + transferred, rate, reused });
  }
  notify();
  let failed = false;
  async function worker() {
    while (!reused && !failed && !stop()) {
      const index = pending.shift();
      if (index === undefined) return;
      const start = index * partSize;
      const body = new Uint8Array(buffer, start, Math.min(partSize, size - start));
      try {
        await client.oxsPart(id, { index, data: encode(body) });
      } catch (error) {
        failed = true;
        throw error;
      }
      transferred += body.length;
      notify();
    }
  }
  const results = await Promise.allSettled([worker(), worker(), worker()]);
  for (const result of results) if (result.status === 'rejected') throw result.reason;
  if (stop()) return false;
  const stored = await client.oxsFinish(id);
  if (stored.digest !== digest || stored.size !== size) throw new Error('invalid_file');
  return true;
}
export const documentPreview = (a: OxsAsset) =>
  a.file.size <= 4 * 1024 * 1024 && /\.(docx|xlsx|pptx)$/i.test(a.file.name);
export const previewable = (a: OxsAsset) => documentPreview(a) || inlinePreview(a);
export function inlinePreview(a: OxsAsset) {
  return [
    'image/png',
    'image/jpeg',
    'image/gif',
    'image/webp',
    'text/plain',
    'application/pdf',
    'video/mp4',
    'audio/mpeg',
    'audio/wave',
    'audio/ogg',
    'video/webm',
  ].includes(a.media || '');
}
export async function content(client: Client, a: OxsAsset, preview = false) {
  const { id, size, digest } = a.file;
  if (!size || size > maxSize) throw new Error('invalid_size');
  if (preview && documentPreview(a)) {
    const part = await client.oxsRead(id, { index: 0, digest, purpose: 'document' });
    return new Blob([Uint8Array.from(atob(part.data), (c) => c.charCodeAt(0))], { type: 'text/plain' });
  }
  const result = new Uint8Array(size);
  for (let index = 0; index * partSize < size; index++) {
    const part = await client.oxsRead(id, { index, digest, purpose: preview ? 'preview' : 'download' });
    const raw = atob(part.data);
    if (part.index !== index || raw.length !== Math.min(partSize, size - index * partSize))
      throw new Error('invalid_file');
    for (let i = 0; i < raw.length; i++) result[index * partSize + i] = raw.charCodeAt(i);
  }
  if ((await checksum(result.buffer)) !== digest) throw new Error('file_changed');
  return new Blob([result], { type: preview && previewable(a) ? a.media : 'application/octet-stream' });
}
export function save(name: string, blob: Blob) {
  const link = document.createElement('a');
  const url = URL.createObjectURL(blob);
  try {
    link.href = url;
    link.download = name;
    document.body.append(link);
    link.click();
  } finally {
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 30000);
  }
}
