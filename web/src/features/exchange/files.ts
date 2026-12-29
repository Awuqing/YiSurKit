import type { Client, ExchangeField, ExchangeJob } from '../../../../sdk/typescript/src';
import { checksum, encode, save } from '../oxs/transfer';
import { tr, type Lang } from '../../system/shared';

export const chunk = 256 * 1024;
export const maxUpload = 8 * 1024 * 1024;
export const formats = [
  { value: 'xlsx', label: 'Excel (.xlsx)' },
  { value: 'csv', label: 'CSV' },
  { value: 'json', label: 'JSON' },
];
export const resources = (lang: Lang) => [
  { value: 'users', label: tr(lang)('用户资料', 'Users') },
  { value: 'units', label: tr(lang)('部门资料', 'Departments') },
];
export function labels(lang: Lang) {
  const t = tr(lang);
  return {
    uploading: t('上传中', 'Uploading'),
    queued: t('待执行', 'Queued'),
    running: t('执行中', 'Running'),
    completed: t('已完成', 'Completed'),
    partial: t('有错误', 'Row errors'),
    failed: t('失败', 'Failed'),
    cancelled: t('已取消', 'Cancelled'),
    import: t('导入', 'Import'),
    export: t('导出', 'Export'),
    users: t('用户资料', 'Users'),
    units: t('部门资料', 'Departments'),
    archive: t('归档', 'Archive'),
    restore: t('恢复', 'Restore'),
    trash: t('回收', 'Trash'),
    purge: t('永久删除', 'Delete permanently'),
    cancel: t('取消', 'Cancel'),
    plain: t('原值', 'Original'),
    mask: t('仅首字', 'Initial'),
    phone: t('手机号脱敏', 'Mask phone'),
    email: t('邮箱脱敏', 'Mask email'),
    identifier: t('标识脱敏', 'Mask ID'),
    yesno: t('是 / 否', 'Yes / No'),
    date: t('日期', 'Date'),
    datetime: t('UTC 时间', 'UTC time'),
  } as Record<string, string>;
}
export const fieldLabel = (field: ExchangeField, lang: Lang) =>
  lang === 'zh-CN' ? field.label : field.key;
export function saveSample(name: string, data: string) {
  const raw = atob(data);
  save(name, new Blob([Uint8Array.from(raw, (c) => c.charCodeAt(0))]));
}
export async function uploadSource(
  client: Client,
  file: File,
  resource: string,
  format: string,
  update: (percent: number) => void,
) {
  const buf = await file.arrayBuffer();
  const digest = await checksum(buf);
  const job = await client.exchangeCreate({
    kind: 'import',
    plan: { resource, format, columns: [] },
    size: file.size,
    digest,
  });
  try {
    for (let i = 0; i * chunk < file.size; i++) {
      const data = new Uint8Array(buf, i * chunk, Math.min(chunk, file.size - i * chunk));
      await client.exchangeUpload(job.id, { index: i, data: encode(data) });
      update(Math.min(100, Math.floor(((i + 1) * chunk * 100) / file.size)));
    }
    const result = await client.exchangeHeaders(job.id);
    return { job, ...result };
  } catch (error) {
    try {
      await client.exchangeAction(job.id, { action: 'cancel', revision: job.revision });
    } catch {
      /* 源文件过期后服务端会自动回收。 */
    }
    throw error;
  }
}
export async function downloadResult(client: Client, job: ExchangeJob) {
  const size = job.resultSize ?? 0;
  if (size <= 0 || size > 64 * 1024 * 1024) throw new Error('invalid_size');
  const result = new Uint8Array(size);
  for (let index = 0; index * chunk < size; index++) {
    const part = await client.exchangeDownload(job.id, { index });
    const raw = atob(part.data);
    if (part.index !== index || raw.length !== Math.min(chunk, size - index * chunk))
      throw new Error('invalid_part');
    for (let i = 0; i < raw.length; i++) result[index * chunk + i] = raw.charCodeAt(i);
  }
  if ((await checksum(result.buffer)) !== job.resultDigest) throw new Error('invalid_digest');
  const name =
    job.resource +
    '-' +
    (job.kind === 'import' ? 'errors' : 'export') +
    '-' +
    job.id.slice(0, 8) +
    '.' +
    job.format;
  save(name, new Blob([result]));
}
