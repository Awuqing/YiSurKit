import { Alert, Button, Checkbox, Drawer, Flex, Modal, Popconfirm, Spin, Table, Tag, theme } from 'antd';
import { useMemo, useState } from 'react';
import type {
  Client,
  FileDelta,
  GeneratorEvent,
  ModuleDiff,
  ModuleGrant,
  Spec,
} from '../../../sdk/typescript/src/generated';
import { date, LoadError, tr, useAction, useLoad, type Lang } from '../system/shared';

export type ToolClient = Pick<
  Client,
  | 'generatorDialect'
  | 'generatorSource'
  | 'generatorCompare'
  | 'generatorRevise'
  | 'generatorHistory'
  | 'generatorPatterns'
  | 'generatorPatternVersions'
  | 'generatorPatternSave'
  | 'generatorCompose'
>;
type Common = { lang: Lang; client: ToolClient; spec: Spec; close: () => void };

export function Timeline({ lang, client, spec, close, copy }: Common & { copy: (v: Spec) => void }) {
  const t = tr(lang);
  const [page, setPage] = useState(1);
  const data = useLoad(
    () => client.generatorHistory(spec.name, { limit: 10, offset: 10 * (page - 1) }),
    String(page),
    lang,
  );
  return (
    <Modal
      open
      onCancel={close}
      title={t('生成历史', 'Generation history') + ' · ' + spec.name}
      footer={null}
      width={880}
    >
      <LoadError request={data} lang={lang} />
      <Table<GeneratorEvent>
        size="small"
        scroll={{ x: 680 }}
        rowKey="revision"
        loading={data.loading}
        dataSource={data.data?.items}
        pagination={{
          current: page,
          pageSize: 10,
          total: data.data?.total,
          showSizeChanger: false,
          onChange: setPage,
        }}
        expandable={{
          expandedRowRender: (v) => (
            <div className="ys-gen-detail">
              <div>{v.spec.fields.map((f) => f.label + ' · ' + f.name).join(' / ')}</div>
              {v.grants?.map((g) => (
                <div key={g.role}>
                  {g.role} · {g.actions.join(', ')}
                </div>
              ))}
              {v.paths.map((path) => (
                <div key={path}>{path}</div>
              ))}
            </div>
          ),
        }}
        columns={[
          { title: t('版本', 'Version'), dataIndex: 'revision' },
          {
            title: t('操作', 'Action'),
            render: (_, v) =>
              v.action === 'revise' ? t('增量更新', 'Update') : t('首次接入', 'Install'),
          },
          {
            title: t('标题与表名', 'Title / table'),
            render: (_, v) => (
              <>
                {v.spec.title}
                <div>{v.spec.table || 'gen_' + v.spec.name}</div>
              </>
            ),
          },
          { title: t('文件数', 'Files'), render: (_, v) => v.paths.length },
          { title: t('时间', 'Time'), render: (_, v) => date(v.createdAt, lang) },
          {
            title: t('使用', 'Use'),
            render: (_, v) => (
              <Popconfirm
                title={t(
                  '用此版本的字段替换编辑区并新建副本？',
                  'Replace the editor with a copy of these fields?',
                )}
                onConfirm={() => copy(v.spec)}
              >
                <Button size="small">{t('复制结构', 'Copy fields')}</Button>
              </Popconfirm>
            ),
          },
        ]}
      />
    </Modal>
  );
}

// 使用行级公共子序列对齐，超大契约只比较首尾公共区，避免建立无界矩阵。
function differences(before: string, after: string) {
  const lines = (s: string) => (s ? s.replace(/\n$/, '').split('\n') : []);
  const a = lines(before),
    b = lines(after);
  let first = 0,
    x = a.length,
    y = b.length;
  while (first < Math.min(x, y) && a[first] === b[first]) first++;
  while (x > first && y > first && a[x - 1] === b[y - 1]) {
    x--;
    y--;
  }
  const data: { kind: string; line: string; old: number; next: number }[] = [];
  let i = Math.max(0, first - 3),
    j = i;
  const push = (kind: string) => {
    data.push({
      kind,
      line: kind === '+' ? b[j] : a[i],
      old: kind === '+' ? 0 : ++i,
      next: kind === '-' ? 0 : ++j,
    });
  };
  while (i < first) push(' ');
  const nx = x - first,
    ny = y - first;
  if (nx && ny && nx * ny < 1500000) {
    const width = ny + 1;
    const cells = new Uint16Array((nx + 1) * width);
    const pos = (u: number, v: number) => (u - first) * width + (v - first);
    for (let u = x - 1; u >= first; u--)
      for (let v = y - 1; v >= first; v--)
        cells[pos(u, v)] =
          a[u] === b[v]
            ? 1 + cells[pos(u + 1, v + 1)]
            : Math.max(cells[pos(u + 1, v)], cells[pos(u, v + 1)]);
    while (i < x && j < y)
      push(a[i] === b[j] ? ' ' : cells[pos(i + 1, j)] >= cells[pos(i, j + 1)] ? '-' : '+');
  }
  while (i < x) push('-');
  while (j < y) push('+');
  while (i < Math.min(x + 3, a.length) && j < b.length) push(' ');
  return data;
}
function CodeDiff({ file, lang }: { file: FileDelta; lang: Lang }) {
  const t = tr(lang);
  const { token } = theme.useToken();
  const lines = useMemo(() => differences(file.before ?? '', file.after ?? ''), [file]);
  return (
    <div className="ys-gen-detail">
      <div>{file.path}</div>
      {file.protected && (
        <Alert
          type="success"
          title={t(
            '手写区将原样保留，预览不显示其内容。',
            'Hand-written sections stay on disk and are preserved.',
          )}
        />
      )}
      {(file.state === 'manual' || file.state === 'conflict') && (
        <Alert
          type="warning"
          title={t(
            '检测到标记外手工改动，此文件不会被覆盖。下方只比较两版模板。',
            'Edits outside protected sections prevent replacement. Only template versions are compared.',
          )}
        />
      )}
      {lines.length > 0 && (
        <pre className="ys-gen-diff" style={{ borderColor: token.colorBorderSecondary }}>
          {lines.map(({ kind, line, old, next }, index) => (
            <div
              key={index}
              style={{
                background:
                  kind === '+' ? token.colorSuccessBg : kind === '-' ? token.colorErrorBg : undefined,
              }}
            >
              <span style={{ color: token.colorTextSecondary }}>
                {String(old || '').padStart(4)} {String(next || '').padStart(4)}{' '}
              </span>
              {kind} {line}
            </div>
          ))}
        </pre>
      )}
    </div>
  );
}
function Review({
  lang,
  diff,
  client,
  grants,
  close,
  applied,
  compiled,
}: Omit<Common, 'spec'> & {
  diff: ModuleDiff;
  grants: ModuleGrant[];
  compiled: boolean;
  applied: (spec: Spec, rebuild: boolean) => Promise<void>;
}) {
  const t = tr(lang);
  const action = useAction(lang);
  const files = diff.files.filter((v) => v.state !== 'unchanged');
  const [selected, pick] = useState(
    files.filter((v) => v.state === 'change' || v.state === 'add').map((v) => v.path),
  );
  const [active, setActive] = useState(files[0]);
  const blocked = files.some((v) => v.required && v.state === 'conflict');
  const label: Record<string, string> = {
    add: t('新增', 'New'),
    change: t('修改', 'Edit'),
    conflict: t('冲突', 'Conflict'),
    manual: t('保留', 'Keep'),
  };
  const submit = () =>
    void action.run(async () => {
      const result = await client.generatorRevise({
        spec: diff.spec,
        fingerprint: diff.fingerprint,
        paths: selected,
        grants,
      });
      await applied(diff.spec, !!result.rebuild);
    });
  return (
    <div className="ys-gen-detail">
      <Alert
        type={blocked ? 'error' : 'info'}
        title={
          blocked
            ? t(
                '必选文件存在冲突，请在本机核对手工改动后重新比较。',
                'Resolve the required file conflicts locally and review again.',
              )
            : files.length
            ? t(
                '模型依赖文件必须共同更新。现有授权保留，勾选角色会追加授权。',
                'Required files change together. Existing permissions remain and selected grants are added.',
              )
            : t('当前配置与生成文件一致。', 'No differences.')
        }
      />
      {compiled && (
        <Alert
          type="warning"
          title={t(
            '已编译模块保留当前实现。写入后请重新构建服务和前端。',
            'Compiled modules require rebuilding the server and web app.',
          )}
        />
      )}
      {files.length > 0 && (
        <div className="ys-gen-compare">
          <div className="ys-gen-detail">
            {files.map((file) => (
              <Flex key={file.path} gap="small" align="start">
                <Checkbox
                  aria-label={file.path}
                  checked={selected.includes(file.path)}
                  disabled={
                    action.busy || file.required || file.state === 'conflict' || file.state === 'manual'
                  }
                  onChange={(e) =>
                    pick(
                      e.target.checked
                        ? [...selected, file.path]
                        : selected.filter((p) => p !== file.path),
                    )
                  }
                />
                <button
                  type="button"
                  className="ys-gen-pick"
                  aria-pressed={active?.path === file.path}
                  onClick={() => setActive(file)}
                >
                  <Tag color={file.state === 'conflict' ? 'error' : active === file ? 'blue' : undefined}>
                    {label[file.state]}
                  </Tag>
                  {file.path.split('/').at(-1)}
                  {file.required ? t(' · 必选', ' · Required') : ''}
                </button>
              </Flex>
            ))}
          </div>
          {active && <CodeDiff file={active} lang={lang} />}
        </div>
      )}
      <Flex gap="small" justify="end">
        <Button onClick={close}>{t('返回编辑', 'Back')}</Button>
        <Popconfirm
          title={t(
            '写入选中文件并应用可兼容的迁移？',
            'Write the selected files and apply compatible migrations?',
          )}
          onConfirm={submit}
        >
          <Button type="primary" loading={action.busy} disabled={!selected.length || blocked}>
            {t('应用增量更新', 'Apply update')} ({selected.length})
          </Button>
        </Popconfirm>
      </Flex>
    </div>
  );
}
export function Delta({
  lang,
  client,
  spec,
  close,
  ...props
}: Common & {
  compiled: boolean;
  grants: ModuleGrant[];
  applied: (spec: Spec, rebuild: boolean) => Promise<void>;
}) {
  const t = tr(lang);
  const data = useLoad(() => client.generatorCompare(spec), JSON.stringify(spec), lang);
  return (
    <Drawer open size="large" title={t('代码差异', 'Code changes') + ' · ' + spec.name} onClose={close}>
      <LoadError request={data} lang={lang} />
      {data.loading && <Spin />}
      {data.data && <Review lang={lang} client={client} close={close} diff={data.data} {...props} />}
    </Drawer>
  );
}
