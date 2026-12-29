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
    return t('文件信息不一致，请刷新后重新下载', 'File information changed. Refresh and download again.');
  }
  if (error instanceof APIError) {
    const { status, problem } = error;
    if (problem.code === 'task_busy')
      return t(
        '任务未启用或正在运行，请刷新后重试',
        'Enable this task or wait for its current run to finish.',
      );
    if (problem.code === 'file_unavailable')
      return t('文件暂不可用，请稍后重试', 'File unavailable. Try again later.');
    if (problem.code === 'storage_unavailable')
      return t('文件写入失败，请检查存储状态', 'Upload failed. Check storage health.');
    if (status === 401) return t('会话已过期，请重新登录', 'Sign in again to continue.');
    if (status === 403) return t('当前账号无操作权限', 'Access denied.');
    if (status === 404) return t('记录已不可用，请刷新', 'Record unavailable. Refresh the list.');
    if (status === 409)
      return t(
        '标识已存在或记录已更新，请核对标识或刷新后重试',
        'The key already exists or the record changed. Check the key or refresh and try again.',
      );
    if (status === 400) return t('输入不符合要求，请核对后重试', 'Check the input and try again.');
    if (status === 429) return t('操作频繁，请稍后重试', 'Too many requests. Try again shortly.');
  }
  return t('请求失败，请检查连接后重试', 'Request failed. Check the connection and try again.');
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
  const [size, resize] = useState(20);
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
      okText={text('确认', 'Confirm')}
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
                <span>{columns[0][1](row)}</span>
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
      <Pagination
        size="small"
        align="end"
        current={page}
        total={data.total}
        pageSize={size}
        onChange={change}
        showSizeChanger={!compact && data.total > 20}
        pageSizeOptions={[20, 50, 100]}
        showTotal={(n) => text('共 ' + n + ' 条', n + ' records')}
        simple={compact && data.total > size * 3}
      />
    </>
  );
}
