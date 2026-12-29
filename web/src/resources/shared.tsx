import { formatDate, hasRegion, pageSize } from '../system/region';
import { Alert, Button, Empty, Flex, Grid, Modal, Pagination, Spin, Table, Tag } from 'antd';
import dayjs from 'dayjs';
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { APIError, type Client, type Page } from '../../../sdk/typescript/src';

export type Text = (zh: string, en: string) => string;
export interface BaseProps {
  client: Client;
  text: Text;
}

export function date(seconds?: number) {
  if (seconds && hasRegion()) return formatDate(seconds, document.documentElement.lang || 'zh-CN');
  return seconds ? dayjs.unix(seconds).format('YYYY-MM-DD HH:mm:ss') : '—';
}

export function bytes(n: number) {
  if (n < 1024) return n + ' B';
  const index = Math.min(Math.floor(Math.log(n) / Math.log(1024)), 4);
  return Number((n / 1024 ** index).toFixed(2)) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][index];
}

export function describe(error: unknown, t: Text) {
  if (error instanceof Error && error.message === 'read_failed')
    return t('无法读取本地文件，请重新选择', 'Cannot read this file. Choose it again.');
  if (error instanceof Error && ['file_changed', 'invalid_file', 'invalid_size'].includes(error.message)) {
    return t('文件已变化，请刷新后重新下载', 'The file changed. Refresh the list and download again.');
  }
  if (error instanceof APIError) {
    const { status, problem } = error;
    if (problem.code === 'task_busy')
      return t(
        '请先启用任务，或等本次执行结束后再试',
        'Enable this task or wait for its current run to finish.',
      );
    if (problem.code === 'file_referenced')
      return t('该文件正在使用，请先查看业务引用', 'This file is in use. Check its references first.');
    if (problem.code === 'references_unavailable')
      return t('暂时无法核对业务引用，已保留原文件', 'References could not be checked. The file was kept.');
    if (problem.code === 'file_unavailable')
      return t('文件暂不可用，请稍后重试', 'File unavailable. Try again later.');
    if (problem.code === 'storage_unavailable')
      return t('上传失败，请检查文件存储是否可用', 'Upload failed. Check that file storage is available.');
    if (status === 401) return t('登录已过期，请重新登录', 'Sign in again to continue.');
    if (status === 403) return t('当前账号没有操作权限', 'You do not have permission to do this.');
    if (status === 404) return t('找不到这条记录，请刷新列表', 'Record not found. Refresh the list.');
    if (status === 409)
      return t('记录已更新，请刷新列表后重试', 'The record changed. Refresh the list and try again.');
    if (status === 400) return t('请检查填写的内容', 'Check the values you entered.');
    if (status === 429) return t('操作过于频繁，请稍后重试', 'Too many requests. Try again shortly.');
    if (status >= 500) return t('服务暂不可用，请稍后重试', 'Service unavailable. Try again later.');
  }
  return t('连接失败，请检查网络', 'Check your connection and try again.');
}

// 只采用最后一次查询。切换筛选条件时不把上一页的数据当作新结果。
export function useData<T>(load: () => Promise<T>) {
  const [version, bump] = useState(0);
  const refresh = useCallback(() => bump((n) => n + 1), []);
  const [state, setState] = useState<{ data?: T; error?: unknown; busy: boolean }>({ busy: true });
  useEffect(() => {
    let active = true;
    setState({ busy: true });
    load().then(
      (data) => {
        if (active) setState({ data, busy: false });
      },
      (error) => {
        if (active) setState({ error: error ?? new Error(), busy: false });
      },
    );
    return () => {
      active = false;
    };
  }, [load, version]);
  return { ...state, refresh };
}

type PageData<T> = { items: T[]; total: number };

export function useRows<T>(query: (page: Page) => Promise<PageData<T>>) {
  const [page, move] = useState(1);
  const [size, resize] = useState(pageSize);
  const load = useCallback(async () => {
    const data = await query({ offset: (page - 1) * size, limit: size });
    return { ...data, page };
  }, [query, page, size]);
  const state = useData(load);
  const { data } = state;
  useEffect(() => {
    if (data && data.page === page && page > 1 && !data.items.length) {
      move(Math.max(1, Math.ceil(data.total / size)));
    }
  }, [data, page, size]);
  const change = (next: number, limit = size) => {
    move(limit === size ? next : 1);
    resize(limit);
  };
  return { ...state, page, size, change };
}

export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const running = useRef(false);
  async function run(action: () => Promise<void>) {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    setError(undefined);
    try {
      await action();
    } catch (err) {
      setError(err ?? new Error());
    } finally {
      running.current = false;
      setBusy(false);
    }
  }
  return { busy, error, run, clear: () => setError(undefined) };
}

export function Failure({ error, text, retry }: { error: unknown; text: Text; retry?: () => void }) {
  return error ? (
    <Alert
      type="error"
      title={describe(error, text)}
      action={
        retry && (
          <Button size="small" onClick={retry}>
            {text('重试', 'Retry')}
          </Button>
        )
      }
    />
  ) : null;
}

export function Refresh({ text, state }: { text: Text; state: { busy: boolean; refresh(): void } }) {
  return (
    <Button loading={state.busy} onClick={state.refresh}>
      {text('刷新', 'Refresh')}
    </Button>
  );
}

export function Confirm({
  text,
  title,
  content,
  danger = false,
  onCancel,
  onConfirm,
}: {
  text: Text;
  title: string;
  content: ReactNode;
  danger?: boolean;
  onCancel(): void;
  onConfirm(): Promise<void>;
}) {
  const action = useAction();
  return (
    <Modal
      open
      title={title}
      okText={danger ? text('确认删除', 'Delete') : text('确认执行', 'Run now')}
      okButtonProps={{ danger }}
      cancelText={text('取消', 'Cancel')}
      confirmLoading={action.busy}
      cancelButtonProps={{ disabled: action.busy }}
      onCancel={() => {
        if (!action.busy) onCancel();
      }}
      onOk={() => action.run(onConfirm)}
    >
      <Flex vertical gap="small" className="yk-resource-detail">
        {content}
        <Failure error={action.error} text={text} />
      </Flex>
    </Modal>
  );
}

// 保留完整编号，先显示容易核对的首尾部分。
export function Reference({ value }: { value: string }) {
  if (!value || value.length <= 16) return <>{value || '—'}</>;
  return (
    <details className="yk-resource-reference">
      <summary title={value}>
        {value.slice(0, 6)}…{value.slice(-5)}
      </summary>
      <span>{value}</span>
    </details>
  );
}

export function Status({ ok, children }: { ok?: boolean; children: ReactNode }) {
  return <Tag color={ok === undefined ? 'default' : ok ? 'success' : 'error'}>{children}</Tag>;
}

type Column<T> = readonly [label: string, render: (row: T) => ReactNode, width?: number];

export function Rows<T extends object>({
  text,
  state,
  rowKey,
  columns,
  actions,
}: {
  text: Text;
  state: ReturnType<typeof useRows<T>>;
  rowKey(row: T): string;
  columns: Column<T>[];
  actions?: (row: T) => ReactNode;
}) {
  const compact = !Grid.useBreakpoint().lg;
  const { data, busy, error, refresh, page, size, change } = state;
  if (error) return <Failure error={error} text={text} retry={refresh} />;
  if (busy || !data)
    return (
      <div className="yk-resource-loading">
        <Spin />
      </div>
    );
  if (data.items.length === 0)
    return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={text('暂无记录', 'No records')} />;
  const heading = text('操作', 'Actions');
  const headers: Column<T>[] = actions ? [...columns, [heading, actions, 156]] : columns;
  return (
    <>
      {compact ? (
        <div className="yk-resource-list">
          {data.items.map((row) => (
            <article key={rowKey(row)} className="yk-resource-entry">
              <Flex justify="space-between" align="center" gap="small" wrap>
                <div className="yk-resource-detail">{columns[0][1](row)}</div>
                {actions?.(row)}
              </Flex>
              <dl>
                {columns.slice(1).map(([label, render]) => (
                  <div key={label}>
                    <dt>{label}</dt>
                    <dd>{render(row)}</dd>
                  </div>
                ))}
              </dl>
            </article>
          ))}
        </div>
      ) : (
        <Table<T>
          size="small"
          pagination={false}
          tableLayout="fixed"
          rowKey={rowKey}
          dataSource={data.items}
          columns={headers.map(([title, render, width], i) => ({
            title,
            key: String(i),
            width,
            render: (_, row) => render(row),
          }))}
        />
      )}
      {data.total > 20 && (
        <Pagination
          size="small"
          align="end"
          current={page}
          total={data.total}
          pageSize={size}
          onChange={change}
          showSizeChanger={!compact && data.total > 20}
          pageSizeOptions={[10, 20, 50, 100]}
          showTotal={(n) => text('共 ' + n + ' 条', n + ' records')}
          simple={compact && data.total > size * 3}
        />
      )}
    </>
  );
}
