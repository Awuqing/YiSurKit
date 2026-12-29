import { useEffect, useState } from 'react';
import { Alert, Button, Checkbox, Drawer, Flex, Input, InputNumber, Modal, Select, theme } from 'antd';
import type { Archive, Field, Result, Spec, Templates } from '../../../sdk/typescript/src/generated';
import { download, example, field, flags, issue, kinds, maxFields } from './model';
import './generator.css';

export interface GeneratorProps {
  lang: 'zh-CN' | 'en-US';
  templates(): Promise<Templates>;
  preview(input: Spec): Promise<Result>;
  archive(input: Spec): Promise<Archive>;
}

function message(error: unknown, en: boolean, fallback: string) {
  const status = (error as { status?: number } | undefined)?.status;
  if (status === 401) return en ? 'Sign in again to continue.' : '会话已过期，请重新登录';
  if (status === 403) return en ? 'Code generation requires permission.' : '当前账号无代码生成权限';
  if (status === 429) return en ? 'Too many requests. Try again shortly.' : '操作频繁，请稍后重试';
  return fallback;
}

export function Generator({ lang, templates, preview, archive }: GeneratorProps) {
  const en = lang === 'en-US';
  const { token } = theme.useToken();
  const [spec, setSpec] = useState(() => example(en));
  const [choices, setChoices] = useState<Spec[]>([]);
  const [source, setSource] = useState('example');
  const [pending, setPending] = useState<string>();
  const [dirty, setDirty] = useState(false);
  const [retry, setRetry] = useState(0);
  const [templatesError, setTemplatesError] = useState(false);
  const [failure, setFailure] = useState('');
  const [busy, setBusy] = useState(false);
  const [view, setView] = useState<Result & { model: Spec }>();
  const [current, setCurrent] = useState(0);
  const [archiveError, setArchiveError] = useState('');
  const [copyState, setCopyState] = useState<'ok' | 'error'>();
  const file = view?.files[current];

  useEffect(() => {
    if (!dirty && source === 'example') setSpec(example(en));
  }, [dirty, source, en]);

  useEffect(() => {
    let active = true;
    setTemplatesError(false);
    templates().then(({ items }) => {
      if (active) setChoices(items);
    }).catch(() => {
      if (active) {
        setChoices([]);
        setTemplatesError(true);
      }
    });
    return () => { active = false; };
  }, [templates, retry]);

  function change(next: Spec) {
    setSpec(next);
    setDirty(true);
    setFailure('');
    setView(undefined);
  }

  function changeField(index: number, delta: Partial<Field>) {
    change({ ...spec, fields: spec.fields.map((item, i) => i === index ? { ...item, ...delta } : item) });
  }

  function replace(value: string) {
    setPending(undefined);
    const next = value === 'example' ? example(en)
      : value === 'new' ? { name: '', title: '', fields: [field()] }
      : choices.find((item) => 'table:' + item.name === value);
    if (!next) return;
    change(next);
    setDirty(false);
    setSource(value);
  }

  async function show() {
    const error = issue(spec, en);
    setFailure(error);
    if (error || busy) return;
    setBusy(true);
    setCopyState(undefined);
    setArchiveError('');
    try {
      const next = await preview(spec);
      if (next.filename !== spec.name + '.zip' || !next.files.length) throw new Error('invalid_preview');
      setCurrent(0);
      setView({ ...next, model: spec });
    } catch (err) {
      setFailure(message(err, en, en ? 'Preview failed. Check field definitions and retry.' : '预览失败，请核对字段配置后重试'));
    } finally {
      setBusy(false);
    }
  }

  async function save() {
    if (!view || busy) return;
    setBusy(true);
    setArchiveError('');
    try {
      download(view.model, await archive(view.model));
    } catch (err) {
      setArchiveError(message(err, en, en ? 'Download failed. Try again or check your browser settings.' : '下载失败，请重试或检查浏览器下载设置'));
    } finally {
      setBusy(false);
    }
  }

  const names = en
    ? { name: 'Field ID', label: 'Label', kind: 'Type', limit: 'Max length', required: 'Required', searchable: 'Search', unique: 'Unique' }
    : { name: '字段标识', label: '字段标题', kind: '类型', limit: '长度上限', required: '必填', searchable: '检索', unique: '唯一' };
  const kindNames = en ? ['Text', 'Integer', 'Decimal', 'Boolean', 'Date'] : ['文本', '整数', '小数', '布尔', '日期'];
  const kindOptions = kinds.map((value, i) => ({ value, label: kindNames[i] }));
  const from = en ? 'Start from' : '配置来源';
  const name = en ? 'Module ID' : '模块标识';
  const title = en ? 'Page title' : '页面标题';
  const action = en ? 'Preview code' : '预览代码';
  const border = { borderColor: token.colorBorderSecondary };

  return (
    <section className="ys-generator" aria-label={en ? 'Code generator' : '代码生成'}
      style={{ ...border, color: token.colorText, background: token.colorBgContainer }}>
      {templatesError && (
        <Alert type="warning" title={en ? 'Table list unavailable. You can still define fields.' : '表结构暂不可用，仍可手动配置字段'}
          action={<Button size="small" onClick={() => setRetry(retry + 1)}>{en ? 'Retry' : '重试'}</Button>} />
      )}
      <div className="ys-gen-header">
        <div>
          <span>{from}</span>
          <Select aria-label={from} value={source} disabled={busy} style={{ width: '100%' }}
            onSelect={(value) => dirty ? setPending(value) : replace(value)}
            options={[
              { value: 'example', label: en ? 'Example' : '示例' },
              { value: 'new', label: en ? 'Blank' : '空白' },
              ...choices.map((item) => ({ value: 'table:' + item.name, label: (en ? 'Table · ' : '数据表 · ') + item.name })),
            ]} />
        </div>
        <label>
          <span>{name}</span>
          <Input aria-label={name} autoComplete="off" placeholder="sample_items" maxLength={40}
            disabled={busy} value={spec.name} onChange={(e) => change({ ...spec, name: e.target.value })} />
        </label>
        <label>
          <span>{title}</span>
          <Input aria-label={title} autoComplete="off" placeholder={en ? 'Item catalog' : '物品目录'} maxLength={80}
            disabled={busy} value={spec.title} onChange={(e) => change({ ...spec, title: e.target.value })} />
        </label>
      </div>
      <div className="ys-gen-headings" style={{ color: token.colorTextSecondary, background: token.colorFillAlter }}>
        <span>{names.name}</span><span>{names.label}</span><span>{names.kind}</span><span>{names.limit}</span>
        <span>{en ? 'Options' : '字段约束'}</span>
      </div>
      {spec.fields.map((item, index) => {
        const row = index + 1;
        const id = (text: string) => text + ' ' + row;
        const remove = id(en ? 'Remove field' : '移除字段');
        return (
          <div className="ys-gen-row" role="group" aria-label={id(en ? 'Field' : '字段')} key={index} style={border}>
            <label>
              <span>{names.name}</span>
              <Input value={item.name} autoComplete="off" maxLength={40} disabled={busy} aria-label={id(names.name)}
                placeholder="display_name" onChange={(e) => changeField(index, { name: e.target.value })} />
            </label>
            <label>
              <span>{names.label}</span>
              <Input value={item.label} autoComplete="off" maxLength={60} disabled={busy} aria-label={id(names.label)}
                placeholder={en ? 'Item name' : '物品名称'} onChange={(e) => changeField(index, { label: e.target.value })} />
            </label>
            <div className="ys-gen-kind">
              <span>{names.kind}</span>
              <Select aria-label={id(names.kind)} disabled={busy} style={{ width: '100%' }} value={item.kind}
                options={kindOptions} onChange={(kind) => changeField(index, { kind, maxLength: undefined })} />
            </div>
            <div className="ys-gen-limit">
              {item.kind === 'text' && <>
                <span>{names.limit}</span>
                <InputNumber aria-label={id(names.limit)} min={1} max={4096} precision={0} placeholder="255"
                  style={{ width: '100%' }} value={item.maxLength ?? null} disabled={busy}
                  onChange={(value) => changeField(index, { maxLength: value ?? undefined })} />
              </>}
            </div>
            <Flex className="ys-gen-flags" gap="small" wrap>
              {flags.map((key) => (
                <Checkbox key={key} checked={item[key]} disabled={busy} aria-label={id(names[key])}
                  onChange={(e) => changeField(index, { [key]: e.target.checked })}>{names[key]}</Checkbox>
              ))}
            </Flex>
            <Button className="ys-gen-remove" aria-label={remove} disabled={busy || spec.fields.length === 1}
              type="link" onClick={() => change({ ...spec, fields: spec.fields.filter((_, i) => i !== index) })}>
              {en ? 'Remove' : '移除'}
            </Button>
          </div>
        );
      })}
      {failure && <Alert type="error" title={failure} />}
      <Flex className="ys-gen-actions" align="center" gap="small" wrap>
        <Button disabled={busy || spec.fields.length >= maxFields}
          onClick={() => change({ ...spec, fields: [...spec.fields, field()] })}>
          {en ? 'Add field' : '添加字段'}
        </Button>
        <span style={{ color: token.colorTextSecondary }}>{spec.fields.length} / {maxFields}</span>
        <Button type="primary" style={{ marginInlineStart: 'auto' }} loading={busy && !view} onClick={show}>{action}</Button>
      </Flex>
      <Modal open={pending !== undefined} title={en ? 'Replace the edited fields?' : '替换已编辑的配置？'}
        onCancel={() => setPending(undefined)} onOk={() => pending && replace(pending)}
        cancelText={en ? 'Cancel' : '取消'} okText={en ? 'Replace' : '替换'} okButtonProps={{ danger: true }}>
        {en ? 'Your current changes will be lost.' : '切换来源会丢弃当前修改。'}
      </Modal>
      <Drawer open={!!view} title={action} size="min(100%, 960px)" destroyOnHidden
        styles={{ wrapper: { boxShadow: 'none' }, body: { padding: token.padding, display: 'flex', flexDirection: 'column', gap: token.marginSM } }}
        onClose={() => { if (!busy) setView(undefined); }}
        extra={<Button type="primary" loading={busy} onClick={save}>{en ? 'Download ZIP' : '下载 ZIP'}</Button>}>
        {view && file && <>
          <Flex align="center" justify="space-between" wrap gap="small">
            <span style={{ overflowWrap: 'anywhere' }}>{view.route}</span>
            <span style={{ color: token.colorTextSecondary }}>
              {en ? view.files.length + ' files' : view.files.length + ' 个文件'}
            </span>
          </Flex>
          <Flex align="center" gap="small">
            <Select aria-label={en ? 'Source file' : '预览文件'} style={{ flex: 1, minWidth: 0 }}
              value={current} onChange={(index) => { setCurrent(index); setCopyState(undefined); }}
              virtual={false}
              labelRender={({ label }) => String(label).split('/').pop()}
              optionRender={(option) => <span style={{ whiteSpace: 'normal', overflowWrap: 'anywhere' }}>{option.label}</span>}
              options={view.files.map((item, i) => ({ value: i, label: item.path }))} />
            <Button onClick={async () => {
              try {
                await navigator.clipboard.writeText(file.content);
                setCopyState('ok');
              } catch {
                setCopyState('error');
              }
            }}>{copyState === 'ok' ? (en ? 'Copied' : '已复制') : (en ? 'Copy' : '复制')}</Button>
          </Flex>
          {copyState === 'error' && <Alert type="warning" title={en ? 'Select the text to copy manually.' : '请选中代码后手动复制'} />}
          {archiveError && <Alert type="error" title={archiveError} />}
          <pre className="ys-gen-code" tabIndex={0} aria-label={file.path}
            style={{ ...border, background: token.colorFillAlter, color: token.colorText }}>{file.content}</pre>
        </>}
      </Drawer>
    </section>
  );
}
