import type { File as StoredFile } from '../../../sdk/typescript/src';

export const limit = 4 * 1024 * 1024;

export function validName(name: string) {
  return (
    name.trim() !== '' &&
    name !== '.' &&
    name !== '..' &&
    !/[\\/\r\n\0]/.test(name) &&
    [...name].length <= 128
  );
}

export function contents(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = reader.onabort = () => reject(new Error('read_failed'));
    reader.onload = () => {
      const data = String(reader.result).split(',')[1];
      if (!data) reject(new Error('read_failed'));
      else resolve(data);
    };
    reader.readAsDataURL(file);
  });
}

export function download(file: StoredFile, encoded: string) {
  if (
    !validName(file.name) ||
    !file.size ||
    file.size > limit ||
    encoded.length > Math.ceil(limit / 3) * 4
  ) {
    throw new Error('invalid_file');
  }
  const binary = atob(encoded);
  if (binary.length !== file.size) throw new Error('invalid_size');
  const data = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) data[i] = binary.charCodeAt(i);
  const href = URL.createObjectURL(
    new Blob([data], { type: 'application/octet-stream' })
  );
  const anchor = document.createElement('a');
  try {
    anchor.href = href;
    anchor.download = file.name;
    document.body.append(anchor);
    anchor.click();
  } finally {
    anchor.remove();
    setTimeout(() => URL.revokeObjectURL(href), 30_000);
  }
}
