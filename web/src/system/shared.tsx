import {
  Alert,
  App,
  Button,
  Empty,
  Pagination,
  Spin,
  Table,
  Tooltip,
} from 'antd';
import type { TableColumnsType } from 'antd';
import CopyOutlined from '@ant-design/icons/CopyOutlined';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { APIError } from '../../../sdk/typescript/src';
import type { Client, User } from '../../../sdk/typescript/src';

export type Lang = 'zh-CN' | 'en-US';
export type Common = {
  client: Client;
  lang: Lang;
  can: (permission: string) => boolean;
  userId: string;
  onMenusChanged?: () => void;
  labels?: Record<string, string>;
  auditNames?: Record<string, string>;
  users?: {
    filter?: string;
    keyword?: string;
    onFilter?: (id: string) => void;
    id?: (user: User) => ReactNode;
    actions?: (user: User) => ReactNode;
    // 宿主可单独允许操作员暂停普通用户登录，不开放角色管理。
    toggleLogin?: (user: User, enabled: boolean) => Promise<void>;
  };
};

export const tr = (lang: Lang) => (zh: string, en: string) =>
  lang === 'zh-CN' ? zh : en;
export function date(seconds: number, lang: Lang) {
  if (!seconds) return '—';
  return new Intl.DateTimeFormat(lang, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).format(seconds * 1000);
}
export function describe(e: unknown, lang: Lang) {
  const t = tr(lang);
  if (e instanceof APIError) {
    const messages: Record<string, string> = {
      invalid_input: 'Check the submitted values',
      revision_conflict: 'This record changed. Refresh and try again.',
      forbidden: 'Permission denied',
      unauthorized: 'Please sign in again',
      account_exists: 'This account already exists',
      role_in_use: 'This role is assigned to a user',
      unit_in_use: 'Remove members and subdepartments first',
      not_found: 'This record no longer exists',
      rate_limited: 'Please try again later',
      sms_required: 'Sign in with a new SMS code first',
    };
    return (
      t(e.problem.message, messages[e.problem.code] || 'Request failed') +
      (e.problem.field ? ' · ' + e.problem.field : '')
    );
  }
  return t('服务连接失败，请重试', 'Unable to connect. Try again.');
}

// 卸载或切换页码时忽略迟到的返回。权限或筛选变动时不再展示旧页内容。
export function useLoad<T>(fn: () => Promise<T>, key: string, lang: Lang) {
  const current = useRef(fn);
  current.current = fn;
  const [index, setIndex] = useState(0);
  const [result, setResult] = useState<{
    key: string;
    data?: T;
    error?: string;
  }>();
  const request = JSON.stringify([key, index]);
  const reload = useCallback(() => setIndex((i) => i + 1), []);
  useEffect(() => {
    let active = true;
    current.current().then(
      (data) => {
        if (active) setResult({ key: request, data });
      },
      (error) => {
        if (active) setResult({ key: request, error: describe(error, lang) });
      },
    );
    return () => {
      active = false;
    };
  }, [request, lang]);
  const settled = result?.key === request;
  return {
    data: settled ? result.data : undefined,
    error: settled ? result.error : undefined,
    loading: !settled,
    reload,
  };
}
export function useAction(lang: Lang) {
  const { message } = App.useApp();
  const pending = useRef(false);
  const [busy, set] = useState(false);
  const run = async (action: () => Promise<void>, success?: string) => {
    if (pending.current) return;
    pending.current = true;
    set(true);
    try {
      await action();
      if (success)
        message.success({ content: success, key: 'kit-saved', duration: 1.6 });
    } catch (error) {
      message.error(describe(error, lang));
    } finally {
      pending.current = false;
      set(false);
    }
  };
  return { busy, run };
}
export function LoadError({
  request,
  lang,
}: {
  request: { error?: string; reload(): void };
  lang: Lang;
}) {
  return request.error ? (
    <Alert
      showIcon
      type="error"
      title={request.error}
      action={
        <Button size="small" onClick={request.reload}>
          {tr(lang)('重试', 'Retry')}
        </Button>
      }
    />
  ) : null;
}
export function Identifier({ value, lang }: { value: string; lang: Lang }) {
  const { message } = App.useApp();
  const t = tr(lang);
  if (!value) return <>—</>;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      message.success(t('已复制', 'Copied'));
    } catch {
      message.error(t('复制失败，请手动复制', 'Unable to copy automatically'));
    }
  };
  return (
    <span className="yk-id">
      <Tooltip title={value}>
        <span>
          {value.length > 16
            ? value.slice(0, 7) + '…' + value.slice(-4)
            : value}
        </span>
      </Tooltip>
      <Button
        size="small"
        type="text"
        aria-label={t('复制编号', 'Copy ID')}
        icon={<CopyOutlined />}
        onClick={copy}
      />
    </span>
  );
}
export function useNarrow() {
  const rule = '(max-width: 760px)';
  const [small, setSmall] = useState(() => window.matchMedia(rule).matches);
  useEffect(() => {
    const q = window.matchMedia(rule);
    const change = () => setSmall(q.matches);
    q.addEventListener('change', change);
    return () => q.removeEventListener('change', change);
  }, []);
  return small;
}
interface ListProps<T extends object> {
  columns: TableColumnsType<T>;
  rowKey: (v: T) => string;
  width?: number;
  rows?: T[];
  loading: boolean;
  compact: (v: T) => ReactNode;
  page?: number;
  total?: number;
  onChange?: (page: number) => void;
  lang: Lang;
}
export const pageSize = 20;
export function Rows<T extends object>({
  columns,
  rowKey,
  rows = [],
  loading,
  compact,
  width = 840,
  page,
  total = 0,
  onChange,
  lang,
}: ListProps<T>) {
  const small = useNarrow();
  const t = tr(lang);
  return (
    <>
      {small ? (
        <Spin spinning={loading}>
          <div className="yk-compact">
            {rows.map((row) => (
              <section key={rowKey(row)}>{compact(row)}</section>
            ))}
            {!rows.length && !loading && (
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} />
            )}
          </div>
        </Spin>
      ) : (
        <Table<T>
          rowKey={rowKey}
          columns={columns}
          loading={loading}
          pagination={false}
          dataSource={rows}
          scroll={{ x: width }}
          size="middle"
        />
      )}
      {page && onChange && total > 0 ? (
        <div className="yk-pager">
          <span>{t('共 ' + total + ' 条', total + ' records')}</span>
          <Pagination
            hideOnSinglePage
            responsive
            size="small"
            showSizeChanger={false}
            current={page}
            total={total}
            pageSize={pageSize}
            onChange={onChange}
          />
        </div>
      ) : null}
    </>
  );
}
export const keyPattern = /^[a-z][a-z0-9_-]{0,62}$/;

export function keyRules(lang: Lang) {
  return [
    { required: true },
    {
      pattern: keyPattern,
      message: tr(lang)(
        '用小写字母开头，可含数字、横线和下划线，最长 63 位',
        'Start with a lowercase letter. Use letters, digits, - and _ (63 max).',
      ),
    },
  ];
}
export const namedRules = [{ required: true, whitespace: true, max: 64 }];
export async function allRoles(client: Client) {
  const rows = [];
  for (let offset = 0; ; ) {
    const res = await client.roles({ offset, limit: 200 });
    rows.push(...res.items);
    offset += res.items.length;
    if (!res.items.length || offset >= res.total) return rows;
  }
}
