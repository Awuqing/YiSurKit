import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Button,
  Descriptions,
  Drawer,
  Empty,
  Flex,
  Form,
  Grid,
  Input,
  InputNumber,
  Pagination,
  Popconfirm,
  Select,
  Table,
  theme,
} from 'antd';
import type { TableColumnsType } from 'antd';
import type { Relation } from '../../../sdk/typescript/src/generated';
import type { Column, PageProps, Permissions, Row, createClient, LinkedData } from './client';

type Props<T extends object, R extends Row> = Omit<PageProps, 'request'> & {
  api: ReturnType<typeof createClient<T, R>>;
  columns: Column[];
  permissions: Permissions;
  relations?: Relation[];
};
const size = 20;

export function ResourcePage<Values extends object, Entry extends Row>({
  api,
  columns: config,
  permissions,
  relations = [],
  can,
  lang = 'zh-CN',
}: Props<Values, Entry>) {
  const fields = useMemo(
    () =>
      config
        .filter((field) => !field.hidden)
        .map(({ label, key, kind }) => ({
          title: label,
          dataIndex: key,
          width: kind === 'text' ? 210 : 132,
        })),
    [config],
  );
  const searchable = config.some((field) => field.searchable);
  const links = relations.filter(
    (v) =>
      can('generated.' + v.target + '.read') && (!v.bridge || can('generated.' + v.bridge + '.read')),
  );
  const details = fields.length < config.length || links.length > 0;
  const [view, inspect] = useState<Entry>();
  const en = lang === 'en-US';
  const compact = Grid.useBreakpoint().sm === false;
  const { token } = theme.useToken();
  const read = can(permissions.read);
  const update = can(permissions.update);
  const remove = can(permissions.remove);
  const [query, setQuery] = useState({ page: 1, q: '' });
  const [data, setData] = useState<{ items: Entry[]; total: number }>({ items: [], total: 0 });
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState('');
  const [editor, setEditor] = useState<Entry | 'new'>();
  const [formError, setFormError] = useState('');

  useEffect(() => {
    if (!read) return;
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setFailure('');
    api
      .list({ offset: (query.page - 1) * size, limit: size, q: query.q }, signal)
      .then((result) => {
        if (signal.aborted) return;
        const last = Math.max(1, Math.ceil(result.total / size));
        if (query.page > last) setQuery({ ...query, page: last });
        else setData(result);
      })
      .catch((error) => {
        if (!signal.aborted) {
          setData({ items: [], total: 0 });
          setFailure(
            error?.code === 'incompatible_record'
              ? en
                ? 'A record does not match the configured fields.'
                : '已有记录超出字段限制，请核对数据或调整配置'
              : en
              ? 'Unable to load records. Try refreshing.'
              : '读取失败，请刷新重试',
          );
        }
      })
      .finally(() => {
        if (!signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [api, read, query, en]);

  function problem(error: unknown) {
    const e = error as { status?: number; code?: string; problem?: { code?: string } } | undefined;
    const code = e?.code ?? e?.problem?.code;
    if (code === 'incompatible_record')
      return en ? 'Check the field limits.' : '记录超出字段限制，请核对后重试';
    if (e?.status === 409 || code === 'record_conflict') {
      return en
        ? 'Check unique values and reopen the latest version.'
        : '请核对唯一字段，并重新打开最新记录';
    }
    if (e?.status === 404 || code === 'not_found') return en ? 'Record unavailable.' : '记录已不可用';
    if (e?.status === 403 || code === 'forbidden') return en ? 'Access denied.' : '当前账号无权操作';
    return en ? 'Operation failed. Check the values and retry.' : '操作失败，请检查填写内容后重试';
  }

  async function edit(id: number) {
    setBusy(true);
    setFailure('');
    setFormError('');
    try {
      setEditor(await api.detail(id));
    } catch (error) {
      setFailure(problem(error));
    } finally {
      setBusy(false);
    }
  }

  async function save(input: Values) {
    if (!editor || busy) return;
    setBusy(true);
    setFormError('');
    try {
      if (editor === 'new') await api.create(input);
      else await api.update(editor.id, editor.revision, input);
      setEditor(undefined);
      setQuery({ ...query, page: editor === 'new' ? 1 : query.page });
    } catch (error) {
      setFormError(problem(error));
    } finally {
      setBusy(false);
    }
  }

  async function discard(row: Entry) {
    if (busy) return;
    setBusy(true);
    setFailure('');
    try {
      await api.remove(row.id, row.revision);
      setQuery({ ...query });
    } catch (error) {
      setFailure(problem(error));
    } finally {
      setBusy(false);
    }
  }

  if (!read) return <Alert type="warning" title={en ? 'Access denied.' : '无读取权限'} />;
  const yes = en ? 'Yes' : '是';
  const no = en ? 'No' : '否';
  const cancel = en ? 'Cancel' : '取消';
  const create = en ? 'Create' : '新增';
  const modify = en ? 'Edit' : '编辑';
  const del = en ? 'Delete' : '删除';
  const value = (v: unknown) => (v == null ? '—' : typeof v === 'boolean' ? (v ? yes : no) : String(v));
  const show = en ? 'Details' : '详情';
  const cell = (row: Entry, key: string) => value((row as Record<string, unknown>)[key]);
  const actions = (row: Entry) => (
    <Flex gap="small" wrap>
      {details && (
        <Button size="small" disabled={busy} onClick={() => inspect(row)}>
          {show}
        </Button>
      )}
      {update && (
        <Button size="small" disabled={busy} onClick={() => edit(row.id)}>
          {modify}
        </Button>
      )}
      {remove && (
        <Popconfirm
          title={(en ? 'Delete record #' : '确认删除记录 #') + row.id + '?'}
          okText={del}
          cancelText={cancel}
          onConfirm={() => discard(row)}
        >
          <Button size="small" disabled={busy} danger>
            {del}
          </Button>
        </Popconfirm>
      )}
    </Flex>
  );
  const columns: TableColumnsType<Entry> = [
    { title: 'ID', dataIndex: 'id', width: 76 },
    ...fields.map((field) => ({ ...field, ellipsis: true, render: value })),
  ];
  if (update || remove || details) {
    columns.push({
      title: en ? 'Actions' : '操作',
      key: 'actions',
      width: 42 + Number(details) * 60 + Number(update) * 60 + Number(remove) * 60,
      render: (_, row) => actions(row),
    });
  }
  const lines = (row: Entry, start: number, end?: number) =>
    fields.slice(start, end).map(({ title, dataIndex }) => (
      <Flex key={dataIndex} justify="space-between" gap="middle" style={{ overflowWrap: 'anywhere' }}>
        <span style={{ color: token.colorTextSecondary }}>{title}</span>
        <span>{cell(row, dataIndex)}</span>
      </Flex>
    ));

  return (
    <Flex vertical gap="middle" style={{ minWidth: 0 }}>
      <Flex wrap align="center" gap="small">
        {searchable && (
          <Input.Search
            aria-label={en ? 'Search' : '搜索'}
            placeholder={en ? 'Search' : '搜索'}
            style={{ width: compact ? '100%' : 230, order: compact ? 1 : 0 }}
            maxLength={256}
            allowClear
            onSearch={(q) => setQuery({ q, page: 1 })}
          />
        )}
        <Button
          style={{ marginInlineStart: 'auto' }}
          disabled={busy}
          onClick={() => setQuery({ ...query })}
        >
          {en ? 'Refresh' : '刷新'}
        </Button>
        {can(permissions.create) && (
          <Button
            type="primary"
            disabled={busy}
            onClick={() => {
              setFormError('');
              setEditor('new');
            }}
          >
            {create}
          </Button>
        )}
      </Flex>
      {failure && <Alert type="error" title={failure} />}
      {compact ? (
        <Flex vertical gap="small" aria-busy={loading}>
          {loading && <span role="status">{en ? 'Loading…' : '加载中…'}</span>}
          {!loading && !failure && !data.items.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} />}
          {data.items.map((row) => (
            <Flex
              key={row.id}
              vertical
              gap="small"
              style={{ paddingBlock: 12, borderTop: '1px solid ' + token.colorBorderSecondary }}
            >
              <Flex align="center" justify="space-between">
                <span>#{row.id}</span>
                {actions(row)}
              </Flex>
              {lines(row, 0, 3)}
              {fields.length > 3 && (
                <details>
                  <summary style={{ cursor: 'pointer' }}>{en ? 'More fields' : '更多字段'}</summary>
                  {lines(row, 3)}
                </details>
              )}
            </Flex>
          ))}
        </Flex>
      ) : (
        <Table<Entry>
          size="small"
          rowKey="id"
          dataSource={data.items}
          columns={columns}
          loading={loading}
          scroll={{ x: 'max-content' }}
          tableLayout="fixed"
          pagination={false}
        />
      )}
      {data.total > 0 && (
        <Pagination
          size="small"
          align="end"
          total={data.total}
          current={query.page}
          pageSize={size}
          showSizeChanger={false}
          onChange={(page) => setQuery({ ...query, page })}
          showTotal={(n) => (en ? n + ' records' : '共 ' + n + ' 条')}
        />
      )}
      {details && (
        <Drawer
          open={!!view}
          destroyOnHidden
          title={show}
          onClose={() => inspect(undefined)}
          size={links.length ? 'min(100%, 840px)' : 'min(100%, 480px)'}
          styles={{ wrapper: { boxShadow: 'none' } }}
        >
          {view && (
            <Descriptions
              column={1}
              items={config.map(({ key, label }) => ({
                key,
                label,
                children: (
                  <span style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                    {cell(view, key)}
                  </span>
                ),
              }))}
            />
          )}
          {view && links.length > 0 && (
            <LinkedRows key={view.id} id={view.id} links={links} load={api.related} en={en} />
          )}
        </Drawer>
      )}
      <Drawer
        open={!!editor}
        destroyOnHidden
        size="min(100%, 480px)"
        title={editor === 'new' ? create : modify}
        styles={{ wrapper: { boxShadow: 'none' } }}
        onClose={() => {
          if (!busy) setEditor(undefined);
        }}
      >
        {editor && (
          <Form
            layout="vertical"
            initialValues={editor === 'new' ? {} : editor}
            disabled={busy}
            onFinish={save}
          >
            {config.map((field) => (
              <Form.Item
                key={field.key}
                name={field.key}
                label={field.label}
                rules={
                  field.required
                    ? [
                        {
                          required: true,
                          ...(field.kind === 'text' ? { whitespace: true } : {}),
                          message: en ? 'Required' : '请填写此项',
                        },
                      ]
                    : undefined
                }
                getValueProps={
                  field.kind === 'boolean'
                    ? (v) => ({ value: v == null ? undefined : Number(v) })
                    : undefined
                }
                normalize={field.kind === 'boolean' ? (v) => (v == null ? null : v === 1) : undefined}
              >
                {field.kind === 'text' ? (
                  field.multiline ? (
                    <Input.TextArea
                      maxLength={field.maxLength || 255}
                      autoSize={{ minRows: 3, maxRows: 8 }}
                      showCount
                    />
                  ) : (
                    <Input maxLength={field.maxLength || 255} showCount />
                  )
                ) : field.kind === 'boolean' ? (
                  <Select
                    aria-label={field.label}
                    allowClear
                    options={[
                      { value: 1, label: yes },
                      { value: 0, label: no },
                    ]}
                  />
                ) : field.kind === 'date' ? (
                  <Input type="date" />
                ) : (
                  <InputNumber
                    precision={field.kind === 'integer' ? 0 : undefined}
                    min={Number.MIN_SAFE_INTEGER}
                    max={Number.MAX_SAFE_INTEGER}
                    style={{ width: '100%' }}
                  />
                )}
              </Form.Item>
            ))}
            <Flex vertical gap="middle">
              {formError && <Alert type="error" title={formError} />}
              <Flex gap="small" justify="end">
                <Button onClick={() => setEditor(undefined)}>{cancel}</Button>
                <Button type="primary" loading={busy} htmlType="submit">
                  {en ? 'Save' : '保存'}
                </Button>
              </Flex>
            </Flex>
          </Form>
        )}
      </Drawer>
    </Flex>
  );
}

function LinkedRows({
  id,
  links,
  load,
  en,
}: {
  id: number;
  links: Relation[];
  load: (id: number, key: string, signal: AbortSignal) => Promise<LinkedData>;
  en: boolean;
}) {
  const [active, choose] = useState(links[0].key);
  const [data, show] = useState<LinkedData>();
  const [error, warn] = useState('');
  const [version, reload] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    show(undefined);
    warn('');
    load(id, active, controller.signal).then(
      (result) => {
        if (!controller.signal.aborted) show(result);
      },
      (e) => {
        if (controller.signal.aborted) return;
        warn(
          e?.status === 422
            ? en
              ? 'Too many related records.'
              : '关联记录超出可显示范围。'
            : en
            ? 'Check link permissions and reference fields.'
            : '请检查关联字段及目标模块权限。',
        );
      },
    );
    return () => controller.abort();
  }, [id, active, load, en, version]);
  return (
    <Flex vertical gap="small">
      <Flex wrap gap="small" align="center">
        {links.map((v) => (
          <Button
            size="small"
            key={v.key}
            type={v.key === active ? 'primary' : 'default'}
            onClick={() => choose(v.key)}
          >
            {v.label}
          </Button>
        ))}
        <Button size="small" onClick={() => reload((v) => v + 1)}>
          {en ? 'Refresh' : '刷新关联'}
        </Button>
      </Flex>
      {error ? (
        <Alert type="warning" title={error} />
      ) : (
        <Table
          size="small"
          loading={!data}
          scroll={{ x: Math.max(380, 170 * (data?.columns.length ?? 0)) }}
          pagination={{ pageSize: 10, showSizeChanger: false, hideOnSinglePage: true }}
          rowKey="index"
          dataSource={data?.rows.map((row, index) => ({ ...row, index }))}
          columns={data?.columns.map((column, index) => ({
            key: column.key,
            title: column.label,
            render: (_, row) => (
              <span style={{ overflowWrap: 'anywhere' }}>{row.values[index] || '—'}</span>
            ),
          }))}
        />
      )}
    </Flex>
  );
}
