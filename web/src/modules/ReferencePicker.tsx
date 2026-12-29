import { useEffect, useState } from 'react';
import { Button, Flex, Select, Typography } from 'antd';
import type { Relation, Spec } from '../../../sdk/typescript/src/generated';
import { columns, createClient, type Column, type Request, type Row } from './client';

type Choice = { label: string; value: number };
type RecordRow = Row & Record<string, unknown>;
const pageSize = 20;

// 关联模块同样经过宿主的会话、接口权限和数据范围。页面不接受配置表中的任意地址。
export async function loadModule(request: Request, name: string, signal: AbortSignal) {
  if (!/^[a-z][a-z0-9_]*$/.test(name)) throw new Error('invalid_module');
  const route = '/v1/generated/' + name;
  const spec = await request<Spec>(route + '/schema', { method: 'GET', signal });
  if (spec.name !== name) throw new Error('invalid_module');
  const fields = columns(spec);
  const api = createClient<Record<string, unknown>, RecordRow>(request, route, fields);
  return { fields, api, relations: spec.relations ?? [] };
}
export type RemoteModule = Awaited<ReturnType<typeof loadModule>>;

export function localLink(links: Relation[], field: Column) {
  return links.find((r) => r.editable && r.field === field.name && (r.kind === 'parent' || r.kind === 'one'));
}

function labelFor(fields: Column[], row: RecordRow): Choice {
  const text = fields.filter((f) => !f.hidden && f.kind === 'text' && !f.multiline && row[f.key]);
  const title = text.find((f) => f.searchable) ?? text[0];
  const label = title ? String(row[title.key]).slice(0, 80) + ' · #' : '#';
  return { label: label + row.id, value: row.id };
}

export function ReferencePicker({
  request,
  target,
  label,
  required,
  en,
  value,
  onChange,
  id,
  disabled,
  exclude,
}: {
  request: Request;
  target: string;
  label: string;
  required: boolean;
  en: boolean;
  value?: number | null;
  onChange?: (id?: number) => void;
  id?: string;
  disabled?: boolean;
  exclude?: Set<number>;
}) {
  const [remote, ready] = useState<RemoteModule>();
  const [failed, fail] = useState(false);
  const [retry, retryLoad] = useState(0);
  const [query, search] = useState({ word: '', page: 1 });
  const [options, setOptions] = useState<Choice[]>([]);
  const [current, select] = useState<Choice>();
  const [total, count] = useState(0);
  const [loading, wait] = useState(false);
  const searchable = !!remote?.fields.some((f) => f.searchable && !f.hidden);
  const word = query.word.trim();
  const exact = /^#[1-9]\d*$/.test(word) || (!searchable && /^[1-9]\d*$/.test(word));

  useEffect(() => {
    const controller = new AbortController();
    ready(undefined);
    fail(false);
    setOptions([]);
    count(0);
    select(undefined);
    if (!disabled)
      loadModule(request, target, controller.signal).then(
        (result) => {
          if (!controller.signal.aborted) ready(result);
        },
        () => {
          if (!controller.signal.aborted) fail(true);
        },
      );
    return () => controller.abort();
  }, [request, target, retry, disabled]);

  // 编辑时即使选中的记录不在第一页，也显示该记录的当前名称。
  useEffect(() => {
    if (!remote || !value || current?.value === value) return;
    const controller = new AbortController();
    remote.api.detail(value, controller.signal).then(
      (row) => {
        if (!controller.signal.aborted) select(labelFor(remote.fields, row));
      },
      () => {
        if (!controller.signal.aborted)
          select({ value, label: en ? 'Choose again' : '原记录不可用，请重新选择' });
      },
    );
    return () => controller.abort();
  }, [remote, value, current?.value, en]);

  useEffect(() => {
    if (!remote) return;
    const controller = new AbortController();
    const { signal } = controller;
    wait(true);
    setOptions([]);
    count(0);
    const timer = setTimeout(
      async () => {
        try {
          if (word && !searchable && !exact) return;
          let result: { items: RecordRow[]; total: number };
          if (exact) {
            const key = Number(word.replace(/^#/, ''));
            if (!Number.isSafeInteger(key)) return;
            const row = await remote.api.detail(key, signal);
            result = { items: [row], total: 1 };
          } else {
            result = await remote.api.list(
              { q: word, offset: (query.page - 1) * pageSize, limit: pageSize },
              signal,
            );
          }
          if (signal.aborted) return;
          setOptions(result.items.map((item) => labelFor(remote.fields, item)));
          count(result.total);
        } catch (e) {
          if (!signal.aborted && (e as { status?: number })?.status !== 404) fail(true);
        } finally {
          if (!signal.aborted) wait(false);
        }
      },
      word && query.page === 1 ? 220 : 0,
    );
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [remote, word, query.page, exact, searchable]);
  if (failed)
    return (
      <Button disabled={disabled} onClick={() => retryLoad((n) => n + 1)}>
        {en ? 'Retry loading records' : '重新加载可选记录'}
      </Button>
    );
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const reset = () => search({ word: '', page: 1 });
  return (
    <Select<number>
      id={id}
      aria-label={label}
      showSearch={{ filterOption: false, onSearch: (word) => search({ word: word.slice(0, 128), page: 1 }) }}
      allowClear={!required}
      value={value ?? undefined}
      disabled={disabled}
      loading={!disabled && (!remote || loading)}
      placeholder={
        searchable
          ? en
            ? 'Search or enter #ID'
            : '输入关键词或 #编号'
          : en
          ? 'Select or enter ID'
          : '选择记录或输入编号'
      }
      notFoundContent={loading ? (en ? 'Loading…' : '加载中…') : en ? 'No available records' : '暂无可选记录'}
      options={options.map((v) => ({ ...v, disabled: exclude?.has(v.value) }))}
      labelRender={({ value: key, label: name }) =>
        name ?? (current?.value === key ? current?.label : '#' + key)
      }
      onChange={(id) => {
        select(options.find((v) => v.value === id));
        onChange?.(id);
        reset();
      }}
      onOpenChange={(open) => {
        if (!open) reset();
      }}
      popupRender={(menu) => (
        <>
          {menu}
          {pages > 1 && (
            <Flex justify="space-between" align="center" onMouseDown={(e) => e.preventDefault()}>
              <Button
                type="link"
                size="small"
                disabled={query.page <= 1}
                onClick={() => search({ ...query, page: query.page - 1 })}
              >
                {en ? 'Previous' : '上一页'}
              </Button>
              <Typography.Text type="secondary">
                {query.page} / {pages}
              </Typography.Text>
              <Button
                type="link"
                size="small"
                disabled={query.page >= pages}
                onClick={() => search({ ...query, page: query.page + 1 })}
              >
                {en ? 'Next' : '下一页'}
              </Button>
            </Flex>
          )}
        </>
      )}
    />
  );
}
