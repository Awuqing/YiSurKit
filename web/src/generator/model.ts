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
      {
        ...field('display_name', en ? 'Item name' : '物品名称'),
        maxLength: 80,
        required: true,
        searchable: true,
        unique: true,
      },
      { ...field('quantity', en ? 'Quantity' : '数量'), kind: 'integer', required: true },
    ],
  };
}

const identifier = /^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$/;
const reserved =
  /^(con|prn|aux|nul|com[0-9]|lpt[0-9]|sqlite|kit|testdata|vendor|node_modules|constructor|prototype)$/;
const system = /^(id|rowid|revision|createdat|updatedat|deletedat|ownerid|unitkey|constructor|prototype)$/;
function label(text: string, limit: number) {
  return text !== '' && text.trim() === text && [...text].length <= limit && !/[\p{C}\p{Zl}\p{Zp}]/u.test(text);
}

export interface Issue {
  input: 'module' | 'title' | 'name' | 'label' | 'length' | 'list';
  row?: number;
  message: string;
}

function nameIssue(name: string, module: boolean, en: boolean): string | undefined {
  const subject = module ? (en ? 'module name' : '模块名') : en ? 'field name' : '字段名';
  if (!name) return en ? 'Enter a ' + subject + '.' : '请填写' + subject;
  if (name.length > 40) return en ? 'Use up to 40 characters.' : subject + '最多 40 个字符';
  if (!identifier.test(name)) {
    const example = module ? 'sample_items' : 'display_name';
    return en
      ? 'Use lowercase words joined by underscores, such as ' + example + '. Digits can follow letters.'
      : subject + '请用小写字母开头，可加数字，单词间用下划线连接，如 ' + example;
  }
  const taken = module
    ? reserved.test(name) || /^(kit|sqlite)_/.test(name)
    : system.test(name.replaceAll('_', ''));
  if (taken)
    return en
      ? 'The system reserves this ' + subject + '. Choose another.'
      : '系统已使用这个' + subject + '，请换一个';
  return undefined;
}

export function issue(spec: Spec, en: boolean): Issue | undefined {
  const moduleError = nameIssue(spec.name, true, en);
  if (moduleError) return { input: 'module', message: moduleError };
  if (!label(spec.title, 80)) {
    const message = !spec.title.trim()
      ? en
        ? 'Enter a page title.'
        : '请填写页面标题'
      : en
      ? 'Use up to 80 visible characters. Remove leading or trailing spaces.'
      : '页面标题最多 80 个可见字符，首尾不要留空格';
    return { input: 'title', message };
  }
  if (spec.fields.every((item) => item.hidden))
    return {
      input: 'list',
      row: 0,
      message: en ? 'Show at least one column in the list.' : '请至少选择一个列表显示字段',
    };
  const used = new Map<string, number>();
  for (const [row, item] of spec.fields.entries()) {
    const problem = (input: Issue['input'], message: string): Issue => ({
      input,
      row,
      message: (en ? 'Row ' + (row + 1) + ' · ' : '第 ' + (row + 1) + ' 行 · ') + message,
    });
    const nameError = nameIssue(item.name, false, en);
    if (nameError) return problem('name', nameError);
    const name = item.name.replaceAll('_', '');
    const previous = used.get(name);
    if (previous) {
      return problem(
        'name',
        en
          ? 'This field name matches row ' + previous + ' when underscores are ignored.'
          : '字段名与第 ' + previous + ' 行重复，比较时忽略下划线',
      );
    }
    used.set(name, row + 1);
    if (!item.label.trim()) return problem('label', en ? 'Enter a display label.' : '请填写显示名称');
    if (!label(item.label, 60)) {
      return problem(
        'label',
        en
          ? 'Use up to 60 visible characters. Remove leading or trailing spaces.'
          : '显示名称最多 60 个可见字符，首尾不要留空格',
      );
    }
    if (
      item.maxLength !== undefined &&
      (!Number.isInteger(item.maxLength) || item.maxLength < 1 || item.maxLength > 4096)
    ) {
      return problem('length', en ? 'Enter a limit between 1 and 4096.' : '最多字数请填 1 至 4096 之间的整数');
    }
  }
  return undefined;
}

export function download(spec: Spec, archive: Archive) {
  if (!identifier.test(spec.name) || archive.filename !== spec.name + '.zip')
    throw new Error('invalid_filename');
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

export function validationProps(validation: Issue | undefined, errorId: string) {
  return (input: Issue['input'], row?: number) =>
    validation?.input === input && validation.row === row
      ? { status: 'error' as const, 'aria-invalid': true, 'aria-describedby': errorId }
      : {};
}
