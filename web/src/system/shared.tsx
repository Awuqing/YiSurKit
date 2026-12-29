import { pageSize, visibleColumn } from './region';
import { App, Button, Empty, Pagination, Spin, Table, Tooltip } from 'antd';
import type { TableColumnsType } from 'antd';
import CopyOutlined from '@ant-design/icons/CopyOutlined';
import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { newKey } from '../../../sdk/typescript/src';
import type { Client, User, Config } from '../../../sdk/typescript/src';
import { tr, type Lang } from './feedback';
export {
  date,
  describe,
  LoadError,
  tr,
  useAction,
  useLoad,
  type Lang,
} from './feedback';
export type Common = {
  client: Client;
  lang: Lang;
  can: (permission: string) => boolean;
  userId: string;
  configTools?: (row: Config, refresh: () => void) => ReactNode;
  onMenusChanged?: () => void;
  onModuleApplied?: (path: string) => Promise<void>;
  labels?: Record<string, string>;
  auditNames?: Record<string, string>;
  permissionNames?: Record<string, string>;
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

export function Identifier({
  value,
  lang,
  label,
  full = false,
}: {
  value: string;
  lang: Lang;
  label?: string;
  full?: boolean;
}) {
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
    <span className={full ? 'yk-id yk-id-full' : 'yk-id'}>
      <Tooltip title={value}>
        <span>
          {label ||
            (!full && value.length > 16
              ? value.slice(0, 7) + '…' + value.slice(-4)
              : value)}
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
export { pageSize };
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
          columns={columns.filter((c) => visibleColumn(c.key))}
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

// 管理员通常只需要命名。保留自定义编号，供跨系统对接时指定。
export function entryKey(kind: 'role' | 'menu' | 'unit') {
  return kind + '_' + newKey().replaceAll('-', '').slice(0, 20);
}
export function keyRules(lang: Lang) {
  return [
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
