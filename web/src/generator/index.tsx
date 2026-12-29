import { useEffect, useId, useRef, useState } from 'react';
import ReloadOutlined from '@ant-design/icons/ReloadOutlined';
import { Alert, Button, Drawer, Flex, Input, Modal, Radio, Select, theme } from 'antd';
import { Fields } from './Fields';
import { Access } from './Access';
import { Delta, Timeline, type ToolClient } from './Delta';
import { Dialect } from './Dialect';
import { Patterns } from './Patterns';
import { Relations } from './Relations';
import type {
  Archive,
  Client,
  GeneratorWorkspace,
  GeneratorSource,
  ModuleGrant,
  Result,
  Spec,
  Table,
  Templates,
} from '../../../sdk/typescript/src/generated';
import { download, example, field, issue, maxFields, validationProps } from './model';
import './generator.css';

export interface GeneratorProps {
  lang: 'zh-CN' | 'en-US';
  project?: Pick<Client, 'generatorWorkspace' | 'applyModule'> & Partial<ToolClient>;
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
  if (status === 400)
    return en ? 'Check the module and field names, then try again.' : '请检查模块名和字段名后重试';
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
  const [original, track] = useState<GeneratorSource>();
  const [tool, display] = useState('');
  const [rebuild, notice] = useState(false);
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
  const invalid = validationProps(validation, errorId);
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
      const tables: Table[] = current?.enabled
        ? [...current.tables]
        : (await templates()).items.map((spec) => ({ name: spec.name, spec }));
      if (current?.limited && project && retry.table && !tables.some((v) => v.name === retry.table)) {
        const result = await project.generatorWorkspace({ search: retry.table });
        const selected = result.tables.find((v) => v.name === retry.table);
        if (selected) tables.push(selected);
      }
      if (active) {
        setChoices(tables);
        setWorkspace(current);
        setGrants((previous) =>
          previous.filter((grant) =>
            current?.roles.some((role) => role.key === grant.role && role.revision === grant.revision),
          ),
        );
      }
    }
    load()
      .catch(() => {
        if (active) {
          setChoices([]);
          setWorkspace(undefined);
          setTemplatesError(true);
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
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
      project
        .generatorWorkspace({ search })
        .then((result) => {
          if (active) setMatches(result.tables);
        })
        .catch(() => {
          if (active) setLookupError(true);
        })
        .finally(() => {
          if (active) setSearching(false);
        });
    }, 260);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [project, workspace, search]);

  const tables = [...choices, ...matches.filter((m) => !choices.some((item) => item.name === m.name))];
  const table = tables.find(
    (item) =>
      'table:' + item.name === source || (source.startsWith('module:') && spec.table === item.name),
  );
  const bound = !!spec.table;
  const integrated = !!workspace?.enabled && !!project && !!onApplied;
  const tools =
    integrated && workspace?.tools && project?.generatorCompare ? (project as ToolClient) : undefined;
  const editing = original?.spec.name === spec.name ? original : undefined;
  const existing = workspace?.modules.includes(spec.name);
  const unused = table?.spec.fields.filter((col) => !spec.fields.some((f) => f.name === col.name)) || [];

  function refresh() {
    setSearch('');
    setFailure('');
    setRetry({ table: table?.name || spec.table || '' });
  }

  function change(next: Spec, retainBase = true) {
    if (retainBase && editing && !editing.spec.table && editing.spec.name === next.name) {
      next = {
        ...next,
        baseFields:
          editing.spec.baseFields ||
          (next.fields.length > editing.spec.fields.length ? editing.spec.fields.length : undefined),
      };
    }
    setSpec(next);
    setOpened(undefined);
    setDirty(true);
    setFailure('');
    setChecking(false);
    setView(undefined);
  }

  function bind(reset = false) {
    if (!table || table.issue || table.bindIssue) return;
    const originals = table.spec.fields;
    const incompatible =
      spec.fields.some(
        (item) =>
          !originals.some(
            (col) =>
              item.name === col.name &&
              item.kind === col.kind &&
              (item.maxLength === col.maxLength ||
                (col.kind === 'text' && !col.maxLength && item.maxLength === 4096)) &&
              item.unique === col.unique &&
              item.required === col.required,
          ),
      ) || unused.some((col) => col.required);
    if (incompatible && !reset) {
      setPending('bind');
      return;
    }
    const fields = (incompatible ? originals : spec.fields).map((item) => {
      const current = spec.fields.find((f) => f.name === item.name);
      return {
        ...item,
        label: current?.label || item.label,
        searchable: current?.searchable ?? item.searchable,
        hidden: current?.hidden,
        multiline: item.kind === 'text' && current?.multiline,
        maxLength: item.kind === 'text' ? item.maxLength || 4096 : undefined,
      };
    });
    setGrants(grants.filter((g) => workspace?.roles.some((r) => r.key === g.role && r.scope === 'all')));
    change({ ...spec, fields, table: table.name });
  }

  function choose(value: string) {
    const selected = tables.find((item) => 'table:' + item.name === value);
    if (selected && !choices.includes(selected)) {
      setChoices([
        ...(workspace?.tables || []),
        ...[table, selected].filter(
          (v): v is Table => !!v && !workspace?.tables.some((item) => item.name === v.name),
        ),
      ]);
    }
    setSearch('');
    if (dirty) setPending(value);
    else replace(value);
  }

  function loadFields(next: Spec) {
    track(undefined);
    setSource('new');
    change(
      { ...next, parent: undefined, table: undefined, baseFields: undefined, relations: undefined },
      false,
    );
    setGrants([]);
    display('');
    notice(false);
  }
  async function loadProject(name: string) {
    if (!tools) return;
    setBusy(true);
    try {
      const result = await tools.generatorSource(name);
      change(result.spec, false);
      track(result);
      notice(false);
      setDirty(false);
      setGrants([]);
      setSource('module:' + name);
    } catch (err) {
      setFailure(
        message(
          err,
          en,
          en ? 'Cannot load this project module.' : '无法读取已接入模块，请核对本机项目。',
        ),
      );
    } finally {
      setBusy(false);
    }
  }
  async function revised(next: Spec, compiled: boolean) {
    display('');
    track({ spec: next, compiled });
    change(next, false);
    setDirty(false);
    setGrants([]);
    notice(compiled);
    if (compiled) refresh();
    else await onApplied?.('/generated/' + next.name);
  }
  function replace(value: string) {
    setPending(undefined);
    if (value === 'bind') {
      bind(true);
      return;
    }
    if (value.startsWith('module:')) {
      void loadProject(value.slice(7));
      return;
    }
    track(undefined);
    notice(false);
    const next =
      value === 'example'
        ? example(en)
        : value === 'new'
        ? { name: '', title: '', fields: [field()] }
        : tables.find((item) => 'table:' + item.name === value)?.spec;
    if (!next) return;
    change(next, false);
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
      setFailure(
        message(
          err,
          en,
          en ? 'Could not open the module. Check your project.' : '暂时无法打开模块，请检查项目后重试',
        ),
      );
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
      setFailure(
        message(err, en, en ? 'Preview unavailable. Try again later.' : '暂时无法预览，请稍后重试'),
      );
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
      setArchiveError(
        message(err, en, en ? 'Download failed. Try again shortly.' : '下载失败，请稍后重试'),
      );
    } finally {
      setBusy(false);
    }
  }

  const generate = en ? 'Generate and connect' : '生成并接入';
  const reload = en ? 'Reload tables and roles' : '刷新数据表和角色';
  const from = integrated ? (en ? 'Data source' : '数据来源') : en ? 'Template' : '选择模板';
  const name = en ? 'Module name' : '模块名';
  const title = en ? 'Page title' : '页面标题';
  const action = en ? 'Preview code' : '预览代码';
  const border = { borderColor: token.colorBorderSecondary };

  return (
    <section
      ref={container}
      className="ys-generator"
      aria-label={en ? 'Code generator' : '代码生成'}
      style={{ ...border, color: token.colorText, background: token.colorBgContainer }}
    >
      {templatesError && (
        <Alert
          type="warning"
          title={
            en
              ? 'Cannot load tables. You can still add fields manually.'
              : '无法读取数据表，可手动添加字段'
          }
          action={
            <Button size="small" onClick={refresh}>
              {en ? 'Retry' : '重试'}
            </Button>
          }
        />
      )}
      <div className="ys-gen-header">
        <div>
          <span>{from}</span>
          <Flex gap={4}>
            <Select
              aria-label={from}
              virtual={false}
              value={source}
              disabled={busy || loading}
              loading={loading || searching}
              style={{ flex: 1, minWidth: 0 }}
              showSearch={{ optionFilterProp: 'label', onSearch: setSearch }}
              onOpenChange={(open) => {
                if (!open) setSearch('');
              }}
              notFoundContent={
                lookupError
                  ? en
                    ? 'Unable to look up tables'
                    : '查询失败，请稍后重试'
                  : searching
                  ? en
                    ? 'Searching…'
                    : '查询中…'
                  : en
                  ? 'No matching tables'
                  : '没有匹配的表'
              }
              optionRender={(option) => (
                <span style={{ whiteSpace: 'normal', overflowWrap: 'anywhere' }}>{option.label}</span>
              )}
              onSelect={choose}
              options={[
                { value: 'example', label: en ? 'Example' : '示例' },
                { value: 'new', label: en ? 'Blank' : '空白' },
                ...(tools
                  ? workspace?.modules.map((key) => ({
                      value: 'module:' + key,
                      label: (en ? 'Connected · ' : '已接入 · ') + key,
                    })) ?? []
                  : []),
                ...tables.map((item) => ({
                  value: 'table:' + item.name,
                  disabled: !!item.issue,
                  label:
                    (en ? 'Table · ' : '数据表 · ') +
                    item.name +
                    (item.issue ? ' · ' + (en ? 'Unsupported fields' : item.issue) : ''),
                })),
              ]}
            />
            {integrated && (
              <Button
                aria-label={reload}
                title={reload}
                icon={<ReloadOutlined />}
                disabled={busy || loading}
                onClick={refresh}
              />
            )}
          </Flex>
        </div>
        <label>
          <span>{name}</span>
          <Input
            {...invalid('module')}
            aria-label={name}
            autoComplete="off"
            placeholder="sample_items"
            maxLength={40}
            disabled={busy || !!editing}
            value={spec.name}
            onChange={(e) => change({ ...spec, name: e.target.value })}
          />
        </label>
        <label>
          <span>{title}</span>
          <Input
            {...invalid('title')}
            aria-label={title}
            autoComplete="off"
            placeholder={en ? 'Item catalog' : '物品目录'}
            maxLength={80}
            disabled={busy}
            value={spec.title}
            onChange={(e) => change({ ...spec, title: e.target.value })}
          />
        </label>
        {validation?.row === undefined && feedback}
      </div>
      {tools && (
        <Flex gap="small" align="center" wrap className="ys-gen-store">
          <Button size="small" disabled={busy} onClick={() => display('patterns')}>
            {en ? 'Templates' : '模板管理'}
          </Button>
          {!bound && project?.generatorDialect && (
            <Button size="small" disabled={busy} onClick={() => display('dialect')}>
              {en ? 'Database scripts' : '数据库脚本'}
            </Button>
          )}
          {editing && (
            <Button size="small" disabled={busy} onClick={() => display('history')}>
              {en ? 'History' : '生成历史'}
            </Button>
          )}
          {editing && !bound && (
            <span style={{ color: token.colorTextSecondary }}>
              {en
                ? 'Update labels and visibility or append optional fields. Existing grants are retained.'
                : '可调整显示和搜索选项，或在末尾追加可空字段。现有权限保留。'}
            </span>
          )}
          {spec.note && <span>{spec.note}</span>}
        </Flex>
      )}
      {rebuild && (
        <Alert
          type="warning"
          title={
            en
              ? 'Source files updated. Rebuild your server and frontend.'
              : '已更新源码，请重新构建服务和前端。'
          }
        />
      )}
      {table && !table.issue && (table.primary?.length || table.indexes?.length) ? (
        <details className="ys-gen-store">
          <summary style={{ cursor: 'pointer' }}>
            {en ? 'Source keys and indexes' : '原表主键与索引'}
          </summary>
          <div className="ys-gen-detail" style={{ marginTop: 10 }}>
            {!!table.primary?.length && (
              <span>
                {en ? 'Primary key' : '主键字段'} · {table.primary.join(', ')}
              </span>
            )}
            {table.indexes?.map((index, i) => (
              <span key={i}>
                {index.unique ? (en ? 'Unique index' : '唯一索引') : en ? 'Index' : '普通索引'} ·{' '}
                {index.fields.join(', ')}
              </span>
            ))}
            <span style={{ color: token.colorTextSecondary }}>
              {en
                ? 'Only single-column uniqueness is copied. Composite and ordinary indexes are shown for reference.'
                : '复制结构只采用单列唯一约束，联合索引和普通索引供核对。'}
            </span>
          </div>
        </details>
      ) : null}
      {tools && tool === 'dialect' && (
        <Dialect client={tools} lang={lang} spec={spec} close={() => display('')} />
      )}
      {tools && tool === 'patterns' && (
        <Patterns lang={lang} client={tools} spec={spec} close={() => display('')} copy={loadFields} />
      )}
      {tools && tool === 'history' && (
        <Timeline
          lang={lang}
          client={tools}
          spec={spec}
          close={() => display('')}
          copy={(v) => loadFields({ ...v, name: '', note: undefined })}
        />
      )}
      {tools && editing && tool === 'diff' && (
        <Delta
          lang={lang}
          client={tools}
          spec={spec}
          grants={grants}
          compiled={editing.compiled}
          close={() => display('')}
          applied={revised}
        />
      )}
      {workspace?.limited && !table && (
        <div className="ys-gen-store" style={{ color: token.colorTextSecondary }}>
          {en ? 'Search by name to find more tables.' : '在数据来源中输入表名，可查找更多表。'}
        </div>
      )}
      {integrated && bound && (!table || table.issue || table.bindIssue) && (
        <Alert
          type="warning"
          title={
            en ? 'This table has changed. Select the source again.' : '原表已变更，请重新选择数据来源'
          }
        />
      )}
      {integrated && table && !table.issue && (
        <Flex align="center" wrap gap="small" className="ys-gen-store">
          <Radio.Group
            aria-label={en ? 'Storage' : '保存方式'}
            disabled={busy || !!editing}
            value={bound ? 'original' : 'copy'}
            onChange={(e) =>
              e.target.value === 'original' ? bind() : change({ ...spec, table: undefined })
            }
          >
            <Radio value="copy">{en ? 'Copy structure' : '复制结构'}</Radio>
            <Radio value="original" disabled={!!table.bindIssue}>
              {en ? 'Use existing table' : '读写原表'}
            </Radio>
          </Radio.Group>
          <span style={{ color: token.colorTextSecondary }}>
            {bound
              ? (en
                  ? 'Full data scope only. Edits go to '
                  : '仅可授权全部数据范围的角色，操作直接写入 ') + table.name
              : table.bindIssue
              ? en
                ? 'Existing table is incompatible. A separate table will be created.'
                : table.bindIssue
              : (en ? 'New empty table ' : '新建空表 ') + 'gen_' + spec.name}
          </span>
        </Flex>
      )}
      {tools && workspace && (
        <Relations
          client={tools}
          lang={lang}
          spec={spec}
          table={table}
          modules={workspace.modules}
          busy={busy || loading}
          change={(relations) => change({ ...spec, relations })}
        />
      )}
      <Fields
        en={en}
        fields={spec.fields}
        fixed={editing && !bound ? editing.spec.fields.length : 0}
        onChange={(fields) => change({ ...spec, fields })}
        busy={busy}
        bound={bound}
        invalid={invalid}
        errorRow={validation?.row}
        feedback={feedback}
      />
      {integrated && workspace && (
        <Access
          en={en}
          workspace={workspace}
          parent={spec.parent}
          bound={bound}
          grants={grants}
          busy={busy || loading}
          setGrants={(value) => {
            setDirty(true);
            setFailure('');
            setGrants(value);
          }}
          setParent={(parent) => change({ ...spec, parent })}
        />
      )}
      {workspace && !workspace.enabled && (
        <span className="ys-gen-hint" style={{ color: token.colorTextSecondary }}>
          {en
            ? 'Start with make dev to connect generated code to this project.'
            : '用 make dev 启动即可将生成的代码直接接入项目。'}
        </span>
      )}
      {(existing || opened) && (
        <Alert
          type="info"
          title={
            editing
              ? en
                ? 'Editing connected module'
                : '正在编辑已接入模块'
              : en
              ? 'This module is already connected.'
              : '该模块已接入，换个名称可生成新模块。'
          }
          action={
            <Flex gap="small" align="center" wrap>
              {tools && !editing && (
                <Button size="small" onClick={() => choose('module:' + spec.name)}>
                  {en ? 'Load module' : '载入模块'}
                </Button>
              )}
              <a href={'#' + (opened || '/generated/' + spec.name)}>{en ? 'Open page' : '打开页面'}</a>
            </Flex>
          }
        />
      )}
      {failure && <Alert type="error" title={failure} />}
      <Flex className="ys-gen-actions" align="center" gap="small" wrap>
        {bound ? (
          unused.length > 0 && (
            <Select
              virtual={false}
              aria-label={en ? 'Restore field' : '恢复字段'}
              value={null}
              disabled={busy}
              placeholder={en ? 'Restore field' : '恢复字段'}
              style={{ width: 135 }}
              options={unused.map((f) => ({ label: f.name, value: f.name }))}
              onSelect={(name) => {
                const item = unused.find((f) => f.name === name);
                if (item)
                  change({
                    ...spec,
                    fields: [
                      ...spec.fields,
                      item.kind === 'text' && !item.maxLength ? { ...item, maxLength: 4096 } : item,
                    ],
                  });
              }}
            />
          )
        ) : (
          <Button
            disabled={busy || spec.fields.length >= maxFields}
            onClick={() => change({ ...spec, fields: [...spec.fields, field()] })}
          >
            {en ? 'Add field' : '添加字段'}
          </Button>
        )}
        <span style={{ color: token.colorTextSecondary }}>
          {spec.fields.length} / {maxFields}
        </span>
        <Button
          type={integrated ? 'default' : 'primary'}
          style={{ marginInlineStart: 'auto' }}
          disabled={applying}
          loading={working && !view}
          onClick={show}
        >
          {action}
        </Button>
        {tools && editing ? (
          <Button
            type="primary"
            disabled={loading || busy}
            onClick={() => {
              if (valid()) display('diff');
            }}
          >
            {en ? 'Compare changes' : '比较代码差异'}
          </Button>
        ) : (
          integrated && (
            <Button
              type="primary"
              disabled={loading || working || existing || !!opened}
              loading={applying}
              onClick={apply}
            >
              {generate}
            </Button>
          )
        )}
      </Flex>
      <Modal
        open={pending !== undefined}
        title={en ? 'Replace your edits?' : '替换当前内容？'}
        onCancel={() => setPending(undefined)}
        onOk={() => pending && replace(pending)}
        cancelText={en ? 'Cancel' : '取消'}
        okText={en ? 'Replace' : '替换'}
        okButtonProps={{ danger: true }}
      >
        {pending === 'bind'
          ? en
            ? 'Restore the original field definitions to use this table?'
            : '读写原表需要还原字段结构，匹配的显示设置会保留。'
          : en
          ? 'Loading this template will discard your changes.'
          : '载入模板后，当前修改将丢失。'}
      </Modal>
      <Drawer
        open={!!view}
        title={<span style={{ overflowWrap: 'anywhere' }}>{view?.filename}</span>}
        size="min(100%, 960px)"
        destroyOnHidden
        styles={{
          wrapper: { boxShadow: 'none' },
          body: {
            padding: token.padding,
            display: 'flex',
            flexDirection: 'column',
            gap: token.marginSM,
          },
        }}
        onClose={() => {
          if (!busy) setView(undefined);
        }}
        extra={
          <Flex wrap gap="small">
            <Button
              type={integrated ? 'default' : 'primary'}
              loading={working}
              disabled={applying}
              onClick={save}
            >
              {en ? 'Download ZIP' : '下载 ZIP'}
            </Button>
            {!editing && integrated && (
              <Button
                type="primary"
                disabled={loading || working || existing || !!opened}
                loading={applying}
                onClick={apply}
              >
                {generate}
              </Button>
            )}
          </Flex>
        }
      >
        {view && file && (
          <>
            <Flex align="center" justify="space-between" wrap gap="small">
              <span style={{ overflowWrap: 'anywhere' }}>
                {en ? 'API path' : '接口路径'} · {view.route}
              </span>
              <span style={{ color: token.colorTextSecondary }}>
                {en ? view.files.length + ' files' : view.files.length + ' 个文件'}
              </span>
            </Flex>
            <Flex align="center" gap="small">
              <Select
                aria-label={en ? 'Source file' : '预览文件'}
                style={{ flex: 1, minWidth: 0 }}
                value={current}
                onChange={(index) => {
                  setCurrent(index);
                  setCopyState(undefined);
                }}
                showSearch={{ optionFilterProp: 'label' }}
                labelRender={({ label }) => String(label).split('/').pop()}
                optionRender={(option) => (
                  <span style={{ whiteSpace: 'normal', overflowWrap: 'anywhere' }}>{option.label}</span>
                )}
                options={view.files.map((item, i) => ({ value: i, label: item.path }))}
              />
              <Button
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(file.content);
                    setCopyState('ok');
                  } catch {
                    setCopyState('error');
                  }
                }}
              >
                {copyState === 'ok' ? (en ? 'Copied' : '已复制') : en ? 'Copy file' : '复制内容'}
              </Button>
            </Flex>
            {copyState === 'error' && (
              <Alert
                type="warning"
                title={en ? 'Select the text to copy manually.' : '请选中代码后手动复制'}
              />
            )}
            {failure && <Alert type="error" title={failure} />}
            {archiveError && <Alert type="error" title={archiveError} />}
            <pre
              className="ys-gen-code"
              tabIndex={0}
              aria-label={file.path}
              style={{ ...border, background: token.colorFillAlter, color: token.colorText }}
            >
              {file.content}
            </pre>
          </>
        )}
      </Drawer>
    </section>
  );
}
