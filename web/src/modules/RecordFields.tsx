import { useEffect, useState } from 'react';
import { Alert, App, Button, Drawer, Flex, Form, Input, InputNumber, Select, Spin } from 'antd';
import type { Relation } from '../../../sdk/typescript/src/generated';
import { permissionsFor, type Column, type LinkedData, type PageProps } from './client';
import { loadModule, localLink, ReferencePicker, type RemoteModule } from './ReferencePicker';

type Access = Pick<PageProps, 'request' | 'can'> & { en: boolean };

export function recordProblem(error: unknown, en: boolean) {
  const e = error as { status?: number; code?: string; problem?: { code?: string } } | undefined;
  const code = e?.code ?? e?.problem?.code;
  if (code === 'reference_unavailable')
    return en ? 'Choose an available related record.' : '关联记录不可用，请重新选择';
  if (code === 'invalid_relation') return en ? 'Check the link fields.' : '关联字段已变化，请检查模块配置';
  if (code === 'incompatible_record')
    return en ? 'Check the field limits.' : '记录超出字段限制，请核对后重试';
  if (e?.status === 409 || code === 'record_conflict') {
    return en ? 'Check unique values and reopen the latest version.' : '请核对唯一字段，并重新打开最新记录';
  }
  if (e?.status === 404 || code === 'not_found') return en ? 'Record unavailable.' : '记录已不可用';
  if (e?.status === 403 || code === 'forbidden') return en ? 'Access denied.' : '当前账号无权操作';
  return en ? 'Operation failed. Check the values and retry.' : '操作失败，请检查填写内容后重试';
}

export function RecordFields({
  config,
  links,
  references,
  request,
  can,
  en,
  relation,
  exclude,
}: Access & {
  config: Column[];
  links: Relation[];
  references?: Record<string, string>;
  relation?: Relation;
  exclude?: Set<number>;
}) {
  const yes = en ? 'Yes' : '是';
  const no = en ? 'No' : '否';
  const parentField = relation?.field;
  return (
    <>
      {config.map((field) => {
        if (field.name === parentField) return null;
        const peer = field.name === relation?.peer;
        const target = peer ? relation?.target : references?.[field.name] ?? localLink(links, field)?.target;
        const required = !!field.required || peer;
        const disabled = target !== undefined && (!target || !can(permissionsFor(target).read));
        return (
          <Form.Item
            key={field.key}
            name={field.key}
            label={field.label}
            extra={disabled ? (en ? 'Record access required' : '需要关联记录的查看权限') : undefined}
            rules={
              required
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
              field.kind === 'boolean' ? (v) => ({ value: v == null ? undefined : Number(v) }) : undefined
            }
            normalize={field.kind === 'boolean' ? (v) => (v == null ? null : v === 1) : undefined}
          >
            {target !== undefined ? (
              <ReferencePicker
                request={request}
                target={target}
                label={field.label}
                required={required}
                en={en}
                disabled={disabled || undefined}
                exclude={peer ? exclude : undefined}
              />
            ) : field.kind === 'text' ? (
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
        );
      })}
    </>
  );
}

// 通过目标模块原有的创建接口写入子表或中间表。主记录和其他关联记录不在本次写入中。
export function CreateLinked({
  request,
  can,
  en,
  link,
  parentID,
  rows,
  refresh,
}: Access & {
  link: Relation;
  parentID: number;
  rows: LinkedData;
  refresh: () => void;
}) {
  const { message } = App.useApp();
  const module = link.kind === 'many' ? link.target : link.kind === 'bridge' ? link.bridge : undefined;
  const allowed =
    !!module &&
    !!link.editable &&
    can(permissionsFor(module).read) &&
    can(permissionsFor(module).create) &&
    can(permissionsFor(link.target).read);
  const [open, show] = useState(false);
  const [schema, ready] = useState<RemoteModule>();
  const [error, warn] = useState('');
  const [busy, save] = useState(false);
  const title = link.kind === 'many' ? (en ? 'Add detail' : '新增明细') : en ? 'Link record' : '添加关联';
  useEffect(() => {
    ready(undefined);
    warn('');
    if (!allowed || !open || !module) return;
    const controller = new AbortController();
    const { signal } = controller;
    loadModule(request, module, signal).then(
      (model) => {
        if (signal.aborted) return;
        const has = (name?: string) =>
          model.fields.some((f) => f.name === name && !f.hidden && f.kind === 'integer');
        if (!has(link.field) || (link.kind === 'bridge' && !has(link.peer))) {
          warn(en ? 'The link fields have changed.' : '关联字段已变化，请检查模块配置');
          return;
        }
        ready(model);
      },
      (e) => {
        if (!signal.aborted) warn(recordProblem(e, en));
      },
    );
    return () => controller.abort();
  }, [allowed, open, request, module, en, link.field, link.kind, link.peer]);
  if (!allowed) return null;
  const i = rows.columns.findIndex((col) => col.key === 'id');
  const exclude =
    link.kind === 'bridge' && i >= 0 ? new Set(rows.rows.map((r) => Number(r.values[i]))) : undefined;
  const submit = async (values: Record<string, unknown>) => {
    if (!schema || busy) return;
    const parent = schema.fields.find((f) => f.name === link.field);
    if (!parent) return;
    save(true);
    warn('');
    try {
      await schema.api.create({ ...values, [parent.key]: parentID });
      void message.success(en ? 'Saved' : '已保存');
      show(false);
      refresh();
    } catch (e) {
      warn(recordProblem(e, en));
    } finally {
      save(false);
    }
  };
  return (
    <>
      <Button size="small" type="primary" onClick={() => show(true)}>
        {title}
      </Button>
      <Drawer
        open={open}
        destroyOnHidden
        title={title}
        size="min(100%, 480px)"
        styles={{ wrapper: { boxShadow: 'none' } }}
        onClose={() => {
          if (!busy) show(false);
        }}
      >
        {!schema && !error && <Spin />}
        {error && <Alert type="error" title={error} />}
        {schema && (
          <Form layout="vertical" disabled={busy} onFinish={submit}>
            <RecordFields
              config={schema.fields}
              links={schema.relations}
              relation={link}
              exclude={exclude}
              request={request}
              can={can}
              en={en}
            />
            <Flex gap="small" justify="end">
              <Button onClick={() => show(false)}>{en ? 'Cancel' : '取消'}</Button>
              <Button type="primary" htmlType="submit" loading={busy}>
                {en ? 'Save' : '保存'}
              </Button>
            </Flex>
          </Form>
        )}
      </Drawer>
    </>
  );
}
