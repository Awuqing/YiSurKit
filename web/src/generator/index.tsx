import { useEffect, useId, useRef, useState } from 'react';
import ArrowDownOutlined from '@ant-design/icons/ArrowDownOutlined';
import ArrowUpOutlined from '@ant-design/icons/ArrowUpOutlined';
import DeleteOutlined from '@ant-design/icons/DeleteOutlined';
import ReloadOutlined from '@ant-design/icons/ReloadOutlined';
import { Alert, Button, Checkbox, Drawer, Flex, Input, InputNumber, Modal, Radio, Select, theme } from 'antd';
import { Access } from './Access';
import type { Archive, Client, Field, GeneratorWorkspace, ModuleGrant, Result, Spec, Table, Templates } from '../../../sdk/typescript/src/generated';
import { download, example, field, flags, issue, kinds, maxFields, type Issue } from './model';
import './generator.css';

export interface GeneratorProps {
  lang: 'zh-CN' | 'en-US';
  project?: Pick<Client, 'generatorWorkspace' | 'applyModule'>;
  onApplied?(path: string): Promise<void>;
  templates(): Promise<Templates>;
  preview(input: Spec): Promise<Result>;
  archive(input: Spec): Promise<Archive>;
}

function message(error: unknown, en: boolean, fallback: string) {
  const status = (error as { status?: number } | undefined)?.status;
  const problem = (error as { problem?: { code: string; message: string } })?.problem;
  if (problem && (status === 409 || status === 422)) {
    if (!en) return problem.message;
    const causes: Record<string, string> = {
      module_exists: 'Module name or path is already in use.',
      project_write: 'Check project structure and write permissions.',
      project_changed: 'Project files changed. Review the generated files.',
      module_schema: 'Check the table and migration history.',
      folder_changed: 'Refresh and select a folder again.',
      role_changed: 'Refresh and select roles again.',
      role_scope: 'Existing tables require full access to data.',
      invalid_binding: 'The fields do not match the source table.',
    };
    return causes[problem.code] || fallback;
  }
  if (status === 400) return en ? 'Check the module and field names, then try again.' : '请检查模块名和字段名后重试';
  if (status === 401) return en ? 'Sign in again to continue.' : '登录已过期，请重新登录';
  if (status === 403) return en ? 'You need permission to generate code.' : '当前账号不能生成代码';
  if (status === 429) return en ? 'Too many requests. Try again shortly.' : '操作过于频繁，请稍后重试';
  return fallback;
}

export function Generator({ lang, templates, preview, archive, project, onApplied }: GeneratorProps) {
  const en = lang === 'en-US';
  const { token } = theme.useToken();
  const [spec, setSpec] = useState(() => example(en));
  const [choices, setChoices] = useState<Table[]>([]);
  const [workspace, setWorkspace] = useState<GeneratorWorkspace>();
  const [grants, setGrants] = useState<ModuleGrant[]>([]);
  const [loading, setLoading] = useState(true);
  const [applying, setApplying] = useState(false);
  const [opened, setOpened] = useState<string>();
  const [search, setSearch] = useState('');
  const [matches, setMatches] = useState<Table[]>([]);
  const [searching, setSearching] = useState(false);
  const [lookupError, setLookupError] = useState(false);
  const [source, setSource] = useState('example');
  const [pending, setPending] = useState<string>();
  const [dirty, setDirty] = useState(false);
  const [retry, setRetry] = useState({ table: '' });
  const [templatesError, setTemplatesError] = useState(false);
  const [failure, setFailure] = useState('');
  const [checking, setChecking] = useState(false);
  const container = useRef<HTMLElement>(null);
  const errorId = useId();
  const validation = checking ? issue(spec, en) : undefined;
  const invalid = (input: Issue['input'], row?: number) =>
    validation?.input === input && validation.row === row
      ? { status: 'error' as const, 'aria-invalid': true, 'aria-describedby': errorId }
      : {};
  const feedback = validation && (
    <span id={errorId} role="alert" style={{ color: token.colorError, gridColumn: '1 / -1' }}>
      {validation.message}
    </span>
  );
  const [working, setBusy] = useState(false);
  const busy = working || applying;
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
    setLoading(true);
    async function load() {
      const current = await project?.generatorWorkspace();
      const tables: Table[] = current?.enabled ? [...current.tables]
        : (await templates()).items.map((spec) => ({ name: spec.name, spec }));
      if (current?.limited && project && retry.table && !tables.some((v) => v.name === retry.table)) {
        const result = await project.generatorWorkspace({ search: retry.table });
        const selected = result.tables.find((v) => v.name === retry.table);
        if (selected) tables.push(selected);
      }
      if (active) {
        setChoices(tables);
        setWorkspace(current);
        setGrants((previous) => previous.filter((grant) => current?.roles.some(
          (role) => role.key === grant.role && role.revision === grant.revision,
        )));
      }
    }
    load().catch(() => {
      if (active) {
        setChoices([]);
        setWorkspace(undefined);
        setTemplatesError(true);
      }
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [templates, project, retry]);

  // 只有首批未包含全部表才请求服务端搜索。过期请求不覆盖新输入或已选字段。
  useEffect(() => {
    if (!workspace?.limited || !project || !/^[a-z0-9_]{1,40}$/i.test(search)) {
      setMatches([]);
      setSearching(false);
      setLookupError(false);
      return;
    }
    let active = true;
    setSearching(true);
    setLookupError(false);
    const timer = setTimeout(() => {
      project.generatorWorkspace({ search }).then((result) => {
        if (active) setMatches(result.tables);
      }).catch(() => {
        if (active) setLookupError(true);
      }).finally(() => { if (active) setSearching(false); });
    }, 260);
    return () => { active = false; clearTimeout(timer); };
  }, [project, workspace, search]);

  const tables = [...choices, ...matches.filter((m) => !choices.some((item) => item.name === m.name))];
  const table = tables.find((item) => 'table:' + item.name === source);
  const bound = !!spec.table;
  const integrated = !!workspace?.enabled && !!project && !!onApplied;
  const existing = workspace?.modules.includes(spec.name);
  const unused = table?.spec.fields.filter((col) => !spec.fields.some((f) => f.name === col.name)) || [];

  function refresh() {
    setSearch('');
    setFailure('');
    setRetry({ table: table?.name || spec.table || '' });
  }

  function change(next: Spec) {
    setSpec(next);
    setOpened(undefined);
    setDirty(true);
    setFailure('');
    setChecking(false);
    setView(undefined);
  }

  function changeField(index: number, delta: Partial<Field>) {
    change({ ...spec, fields: spec.fields.map((item, i) => i === index ? { ...item, ...delta } : item) });
  }

  function move(index: number, offset: number) {
    const fields = spec.fields.slice();
    const other = index + offset;
    [fields[index], fields[other]] = [fields[other], fields[index]];
    change({ ...spec, fields });
  }

  function bind(reset = false) {
    if (!table || table.issue || table.bindIssue) return;
    const originals = table.spec.fields;
    const incompatible = spec.fields.some((item) => !originals.some((col) =>
      item.name === col.name && item.kind === col.kind &&
      (item.maxLength === col.maxLength || (col.kind === 'text' && !col.maxLength && item.maxLength === 4096)) &&
      item.unique === col.unique && item.required === col.required)) || unused.some((col) => col.required);
    if (incompatible && !reset) { setPending('bind'); return; }
    const fields = (incompatible ? originals : spec.fields).map((item) => {
      const current = spec.fields.find((f) => f.name === item.name);
      return { ...item, label: current?.label || item.label, searchable: current?.searchable ?? item.searchable,
        hidden: current?.hidden, multiline: item.kind === 'text' && current?.multiline,
        maxLength: item.kind === 'text' ? (item.maxLength || 4096) : undefined };
    });
    setGrants(grants.filter((g) => workspace?.roles.some((r) => r.key === g.role && r.scope === 'all')));
    change({ ...spec, fields, table: table.name });
  }

  function choose(value: string) {
    const selected = tables.find((item) => 'table:' + item.name === value);
    if (selected && !choices.includes(selected)) {
      setChoices([...(workspace?.tables || []), ...[table, selected].filter((v): v is Table =>
        !!v && !workspace?.tables.some((item) => item.name === v.name))]);
    }
    setSearch('');
    if (dirty) setPending(value);
    else replace(value);
  }

  function replace(value: string) {
    setPending(undefined);
    if (value === 'bind') { bind(true); return; }
    const next = value === 'example' ? example(en)
      : value === 'new' ? { name: '', title: '', fields: [field()] }
      : tables.find((item) => 'table:' + item.name === value)?.spec;
    if (!next) return;
    change(next);
    setDirty(false);
    setGrants([]);
    setSource(value);
  }

  function valid() {
    if (busy) return false;
    setFailure('');
    if (issue(spec, en)) {
      setChecking(true);
      requestAnimationFrame(() => {
        const input = container.current?.querySelector<HTMLInputElement>('input[aria-invalid=true]');
        input?.focus({ preventScroll: true });
        input?.scrollIntoView({ block: 'center', inline: 'nearest' });
      });
      return false;
    }
    return true;
  }

  async function apply() {
    if (!project || !onApplied || !integrated || existing || loading || !valid()) return;
    setApplying(true);
    try {
      const result = await project.applyModule({ spec, grants });
      if (result.path !== '/generated/' + spec.name) throw new Error('invalid_module');
      setOpened(result.path);
      setView(undefined);
      await onApplied(result.path);
    } catch (err) {
      setFailure(message(err, en, en ? 'Could not open the module. Check your project.' : '暂时无法打开模块，请检查项目后重试'));
    } finally {
      setApplying(false);
    }
  }

  async function show() {
    if (!valid()) return;
    setBusy(true);
    setCopyState(undefined);
    setArchiveError('');
    try {
      const next = await preview(spec);
      if (next.filename !== spec.name + '.zip' || !next.files.length) throw new Error('invalid_preview');
      setCurrent(0);
      setView({ ...next, model: spec });
    } catch (err) {
      setFailure(message(err, en, en ? 'Preview unavailable. Try again later.' : '暂时无法预览，请稍后重试'));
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
      setArchiveError(message(err, en, en ? 'Download failed. Try again shortly.' : '下载失败，请稍后重试'));
    } finally {
      setBusy(false);
    }
  }

  const names = en
    ? { name: 'Field name', label: 'Display label', kind: 'Type', limit: 'Max length', required: 'Required', searchable: 'Searchable', unique: 'Unique' }
    : { name: '字段名', label: '显示名称', kind: '类型', limit: '最多字数', required: '必填', searchable: '可搜索', unique: '不重复' };
  const kindNames = en ? ['Text', 'Integer', 'Decimal', 'Yes/No', 'Date'] : ['文本', '整数', '小数', '是或否', '日期'];
  const kindOptions = kinds.map((value, i) => ({ value: String(value), label: kindNames[i], title: String(value) }));
  kindOptions.splice(1, 0, { value: 'multiline', label: en ? 'Long text' : '多行文本', title: 'multiline' });
  const display = en ? 'Show in list' : '列表显示';
  const generate = en ? 'Generate and connect' : '生成并接入';
  const reload = en ? 'Reload tables and roles' : '刷新数据表和角色';
  const from = integrated ? (en ? 'Data source' : '数据来源') : (en ? 'Template' : '选择模板');
  const name = en ? 'Module name' : '模块名';
  const title = en ? 'Page title' : '页面标题';
  const action = en ? 'Preview code' : '预览代码';
  const border = { borderColor: token.colorBorderSecondary };

  return (
    <section ref={container} className="ys-generator" aria-label={en ? 'Code generator' : '代码生成'}
      style={{ ...border, color: token.colorText, background: token.colorBgContainer }}>
      {templatesError && (
        <Alert type="warning" title={en ? 'Cannot load tables. You can still add fields manually.' : '无法读取数据表，可手动添加字段'}
          action={<Button size="small" onClick={refresh}>{en ? 'Retry' : '重试'}</Button>} />
      )}
      <div className="ys-gen-header">
        <div>
          <span>{from}</span>
          <Flex gap={4}>
          <Select aria-label={from} virtual={false} value={source} disabled={busy || loading} loading={loading || searching} style={{ flex: 1, minWidth: 0 }}
            showSearch={{ optionFilterProp: 'label', onSearch: setSearch }}
            onOpenChange={(open) => { if (!open) setSearch(''); }}
            notFoundContent={lookupError ? (en ? 'Unable to look up tables' : '查询失败，请稍后重试') :
              searching ? (en ? 'Searching…' : '查询中…') : (en ? 'No matching tables' : '没有匹配的表')}
            optionRender={(option) => <span style={{ whiteSpace: 'normal', overflowWrap: 'anywhere' }}>{option.label}</span>}
            onSelect={choose}
            options={[
              { value: 'example', label: en ? 'Example' : '示例' },
              { value: 'new', label: en ? 'Blank' : '空白' },
              ...tables.map((item) => ({ value: 'table:' + item.name, disabled: !!item.issue,
                label: (en ? 'Table · ' : '数据表 · ') + item.name + (item.issue ? ' · ' + (en ? 'Unsupported fields' : item.issue) : '') })),
            ]} />
          {integrated && <Button aria-label={reload} title={reload} icon={<ReloadOutlined />} disabled={busy || loading} onClick={refresh} />}
          </Flex>
        </div>
        <label>
          <span>{name}</span>
          <Input {...invalid('module')} aria-label={name} autoComplete="off" placeholder="sample_items" maxLength={40}
            disabled={busy} value={spec.name} onChange={(e) => change({ ...spec, name: e.target.value })} />
        </label>
        <label>
          <span>{title}</span>
          <Input {...invalid('title')} aria-label={title} autoComplete="off" placeholder={en ? 'Item catalog' : '物品目录'} maxLength={80}
            disabled={busy} value={spec.title} onChange={(e) => change({ ...spec, title: e.target.value })} />
        </label>
        {validation?.row === undefined && feedback}
      </div>
      {workspace?.limited && !table && <div className="ys-gen-store" style={{ color: token.colorTextSecondary }}>
        {en ? 'Search by name to find more tables.' : '在数据来源中输入表名，可查找更多表。'}
      </div>}
      {integrated && bound && (!table || table.issue || table.bindIssue) && <Alert type="warning"
        title={en ? 'This table has changed. Select the source again.' : '原表已变更，请重新选择数据来源'} />}
      {integrated && table && !table.issue && <Flex align="center" wrap gap="small" className="ys-gen-store">
        <Radio.Group aria-label={en ? 'Storage' : '保存方式'} disabled={busy} value={bound ? 'original' : 'copy'}
          onChange={(e) => e.target.value === 'original' ? bind() : change({ ...spec, table: undefined })}>
          <Radio value="copy">{en ? 'Copy structure' : '复制结构'}</Radio>
          <Radio value="original" disabled={!!table.bindIssue}>{en ? 'Use existing table' : '读写原表'}</Radio>
        </Radio.Group>
        <span style={{ color: token.colorTextSecondary }}>
          {bound ? (en ? 'Full data scope only. Edits go to ' : '仅可授权全部数据范围的角色，操作直接写入 ') + table.name
            : table.bindIssue ? (en ? 'Existing table is incompatible. A separate table will be created.' : table.bindIssue)
            : (en ? 'New empty table ' : '新建空表 ') + 'gen_' + spec.name}
        </span>
      </Flex>}
      <div className="ys-gen-headings" style={{ color: token.colorTextSecondary, background: token.colorFillAlter }}>
        <span>{names.name}</span><span>{names.label}</span><span>{names.kind}</span><span>{names.limit}</span>
        <span>{en ? 'Options' : '选项'}</span><span>{en ? 'Actions' : '操作'}</span>
      </div>
      {spec.fields.map((item, index) => {
        const row = index + 1;
        const id = (text: string) => text + ' ' + row;
        const remove = id(en ? 'Remove field' : '移除字段');
        return (
          <div className="ys-gen-row" role="group" aria-label={id(en ? 'Field' : '字段')} key={index} style={border}>
            <label>
              <span>{names.name}</span>
              <Input {...invalid('name', index)} value={item.name} autoComplete="off" maxLength={40} disabled={busy || bound} aria-label={id(names.name)}
                placeholder="display_name" onChange={(e) => changeField(index, { name: e.target.value })} />
            </label>
            <label>
              <span>{names.label}</span>
              <Input {...invalid('label', index)} value={item.label} autoComplete="off" maxLength={60} disabled={busy} aria-label={id(names.label)}
                placeholder={en ? 'Item name' : '物品名称'} onChange={(e) => changeField(index, { label: e.target.value })} />
            </label>
            <div className="ys-gen-kind">
              <span>{names.kind}</span>
              <Select aria-label={id(names.kind)} disabled={busy || (bound && item.kind !== 'text')} style={{ width: '100%' }}
                value={item.multiline ? 'multiline' : item.kind}
                options={bound ? kindOptions.filter(({ value }) => value === item.kind || item.kind === 'text' && value === 'multiline') : kindOptions}
                onChange={(next) => {
                  const kind = next === 'multiline' ? 'text' : next;
                  changeField(index, { kind, multiline: next === 'multiline', maxLength: item.kind === kind ? item.maxLength : undefined });
                }} />
            </div>
            <div className="ys-gen-limit">
              {item.kind === 'text' && <>
                <span>{names.limit}</span>
                <InputNumber {...invalid('length', index)} aria-label={id(names.limit)} min={1} max={4096} precision={0} placeholder="255"
                  style={{ width: '100%' }} value={item.maxLength ?? null} disabled={busy || bound}
                  onChange={(value) => changeField(index, { maxLength: value ?? undefined })} />
              </>}
            </div>
            <Flex className="ys-gen-flags" gap={6} wrap>
              {flags.map((key) => (
                <Checkbox key={key} checked={item[key]} disabled={busy || (bound && key !== 'searchable')} aria-label={id(names[key])}
                  onChange={(e) => changeField(index, { [key]: e.target.checked })}>{key === 'searchable' ? (en ? 'Search' : '搜索') : key === 'unique' && !en ? '唯一' : names[key]}</Checkbox>
              ))}
              <Checkbox aria-label={id(display)} aria-invalid={invalid('list', index)['aria-invalid']}
                aria-describedby={invalid('list', index)['aria-describedby']} checked={!item.hidden} disabled={busy}
                onChange={(e) => changeField(index, { hidden: !e.target.checked })}>{en ? 'List' : '列表'}</Checkbox>
            </Flex>
            <Flex className="ys-gen-order" justify="end" gap={2}>
              <Button size="small" type="text" icon={<ArrowUpOutlined />} aria-label={id(en ? 'Move up' : '上移字段')}
                disabled={busy || index === 0} onClick={() => move(index, -1)} />
              <Button size="small" type="text" icon={<ArrowDownOutlined />} aria-label={id(en ? 'Move down' : '下移字段')}
                disabled={busy || index === spec.fields.length - 1} onClick={() => move(index, 1)} />
              <Button size="small" type="text" icon={<DeleteOutlined />} aria-label={remove} title={remove}
                disabled={busy || spec.fields.length === 1 || (bound && item.required)}
                onClick={() => change({ ...spec, fields: spec.fields.filter((_, i) => i !== index) })} />
            </Flex>
            {validation?.row === index && feedback}
          </div>
        );
      })}
      {integrated && workspace && <Access en={en} workspace={workspace} parent={spec.parent} bound={bound}
        grants={grants} busy={busy || loading} setGrants={(value) => { setDirty(true); setFailure(''); setGrants(value); }} setParent={(parent) => change({ ...spec, parent })} />}
      {workspace && !workspace.enabled && <span className="ys-gen-hint" style={{ color: token.colorTextSecondary }}>
        {en ? 'Start with make dev to connect generated code to this project.' : '用 make dev 启动即可将生成的代码直接接入项目。'}
      </span>}
      {(existing || opened) && <Alert type="info" title={en ? 'This module is already connected.' : '该模块已接入，换个名称可生成新模块。'}
        action={<a href={'#' + (opened || '/generated/' + spec.name)}>{en ? 'Open page' : '打开页面'}</a>} />}
      {failure && <Alert type="error" title={failure} />}
      <Flex className="ys-gen-actions" align="center" gap="small" wrap>
        {bound ? (unused.length > 0 && <Select virtual={false} aria-label={en ? 'Restore field' : '恢复字段'} value={null} disabled={busy}
          placeholder={en ? 'Restore field' : '恢复字段'} style={{ width: 135 }}
          options={unused.map((f) => ({ label: f.name, value: f.name }))}
          onSelect={(name) => {
            const item = unused.find((f) => f.name === name);
            if (item) change({ ...spec, fields: [...spec.fields, item.kind === 'text' && !item.maxLength ? { ...item, maxLength: 4096 } : item] });
          }} />) : <Button disabled={busy || spec.fields.length >= maxFields}
          onClick={() => change({ ...spec, fields: [...spec.fields, field()] })}>
          {en ? 'Add field' : '添加字段'}
        </Button>}
        <span style={{ color: token.colorTextSecondary }}>{spec.fields.length} / {maxFields}</span>
        <Button type={integrated ? 'default' : 'primary'} style={{ marginInlineStart: 'auto' }} disabled={applying} loading={working && !view} onClick={show}>{action}</Button>
        {integrated && <Button type="primary" disabled={loading || working || existing || !!opened} loading={applying} onClick={apply}>{generate}</Button>}
      </Flex>
      <Modal open={pending !== undefined} title={en ? 'Replace your edits?' : '替换当前内容？'}
        onCancel={() => setPending(undefined)} onOk={() => pending && replace(pending)}
        cancelText={en ? 'Cancel' : '取消'} okText={en ? 'Replace' : '替换'} okButtonProps={{ danger: true }}>
        {pending === 'bind' ? (en ? 'Restore the original field definitions to use this table?' : '读写原表需要还原字段结构，匹配的显示设置会保留。')
          : (en ? 'Loading this template will discard your changes.' : '载入模板后，当前修改将丢失。')}
      </Modal>
      <Drawer open={!!view} title={<span style={{ overflowWrap: 'anywhere' }}>{view?.filename}</span>} size="min(100%, 960px)" destroyOnHidden
        styles={{ wrapper: { boxShadow: 'none' }, body: { padding: token.padding, display: 'flex', flexDirection: 'column', gap: token.marginSM } }}
        onClose={() => { if (!busy) setView(undefined); }}
        extra={<Flex wrap gap="small"><Button type={integrated ? 'default' : 'primary'} loading={working} disabled={applying} onClick={save}>{en ? 'Download ZIP' : '下载 ZIP'}</Button>
          {integrated && <Button type="primary" disabled={loading || working || existing || !!opened} loading={applying} onClick={apply}>{generate}</Button>}
        </Flex>}>
        {view && file && <>
          <Flex align="center" justify="space-between" wrap gap="small">
            <span style={{ overflowWrap: 'anywhere' }}>{en ? 'API path' : '接口路径'} · {view.route}</span>
            <span style={{ color: token.colorTextSecondary }}>
              {en ? view.files.length + ' files' : view.files.length + ' 个文件'}
            </span>
          </Flex>
          <Flex align="center" gap="small">
            <Select aria-label={en ? 'Source file' : '预览文件'} style={{ flex: 1, minWidth: 0 }}
              value={current} onChange={(index) => { setCurrent(index); setCopyState(undefined); }}
              showSearch={{ optionFilterProp: 'label' }}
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
            }}>{copyState === 'ok' ? (en ? 'Copied' : '已复制') : (en ? 'Copy file' : '复制内容')}</Button>
          </Flex>
          {copyState === 'error' && <Alert type="warning" title={en ? 'Select the text to copy manually.' : '请选中代码后手动复制'} />}
          {failure && <Alert type="error" title={failure} />}
          {archiveError && <Alert type="error" title={archiveError} />}
          <pre className="ys-gen-code" tabIndex={0} aria-label={file.path}
            style={{ ...border, background: token.colorFillAlter, color: token.colorText }}>{file.content}</pre>
        </>}
      </Drawer>
    </section>
  );
}
