import type { Archive, Field, Spec } from '../../../sdk/typescript/src/generated';

export const kinds = ['text', 'integer', 'decimal', 'boolean', 'date'] as const;
export const flags = ['required', 'searchable', 'unique'] as const;
export const maxFields = 32;

export function field(name = '', label = ''): Field {
  return { name, label, kind: 'text', required: false, unique: false, searchable: false };
}

export function example(en: boolean): Spec {
  return {
    name: 'sample_items',
    title: en ? 'Item catalog' : '物品目录',
    fields: [
      { ...field('display_name', en ? 'Item name' : '物品名称'), maxLength: 80, required: true, searchable: true, unique: true },
      { ...field('quantity', en ? 'Quantity' : '数量'), kind: 'integer', required: true },
    ],
  };
}

const identifier = /^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$/;
const reserved = /^(con|prn|aux|nul|com[0-9]|lpt[0-9]|sqlite|kit|testdata|vendor|node_modules|constructor|prototype)$/;
const system = /^(id|rowid|revision|createdat|updatedat|deletedat|ownerid|unitkey|constructor|prototype)$/;
function label(text: string, limit: number) {
  return text !== '' && text.trim() === text && [...text].length <= limit && !/[\p{C}\p{Zl}\p{Zp}]/u.test(text);
}

export function issue(spec: Spec, en: boolean) {
  if (!identifier.test(spec.name) || spec.name.length > 40 || reserved.test(spec.name) || /^(kit|sqlite)_/.test(spec.name)) {
    return en ? 'Use a non-reserved module ID such as sample_items (up to 40 characters).' : '请填写有效的模块标识，如 sample_items，最长 40 个字符，不能使用保留名称';
  }
  if (!label(spec.title, 80)) {
    return en ? 'Use a page title of 1–80 visible characters without surrounding spaces.' : '页面标题需为 1 至 80 个可见字符，首尾不留空格';
  }
  const used = new Set<string>();
  for (const [index, item] of spec.fields.entries()) {
    const row = en ? 'Field ' + (index + 1) + ' · ' : '第 ' + (index + 1) + ' 行 · ';
    const name = item.name.replaceAll('_', '');
    if (!identifier.test(item.name) || item.name.length > 40 || system.test(name)) {
      return row + (en ? 'Use a non-reserved field ID such as display_name.' : '请填写有效的字段标识，如 display_name，不能使用系统字段');
    }
    if (used.has(name)) return row + (en ? 'Field IDs must be unique even without underscores.' : '字段标识重复，移除下划线后也需唯一');
    used.add(name);
    if (!label(item.label, 60)) return row + (en ? 'Use 1–60 visible characters for the label.' : '字段标题需为 1 至 60 个可见字符，首尾不留空格');
    if (item.maxLength !== undefined && (!Number.isInteger(item.maxLength) || item.maxLength < 1 || item.maxLength > 4096)) {
      return row + (en ? 'Use a text limit of 1–4096.' : '文本长度上限为 1 至 4096');
    }
  }
  return '';
}

export function download(spec: Spec, archive: Archive) {
  if (!identifier.test(spec.name) || archive.filename !== spec.name + '.zip') throw new Error('invalid_filename');
  const binary = atob(archive.data);
  if (!binary.startsWith('PK\x03\x04')) throw new Error('invalid_archive');
  const bytes = Uint8Array.from(binary, (value) => value.charCodeAt(0));
  const url = URL.createObjectURL(new Blob([bytes], { type: 'application/zip' }));
  const link = document.createElement('a');
  try {
    link.download = archive.filename;
    link.href = url;
    document.body.append(link);
    link.click();
  } finally {
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 30_000);
  }
}
