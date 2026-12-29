import {
  Alert,
  Button,
  Empty,
  Flex,
  Input,
  Modal,
  Popconfirm,
  Select,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useState } from 'react';
import type {
  DesignerCatalog,
  DesignerChart,
  DesignerDocument,
  DesignerField,
  DesignerRendered,
} from '../../../../sdk/typescript/src';
import { date, LoadError, tr, useAction, useLoad } from '../../system/shared';
import { ChartProperties, FieldProperties, Roles } from './Properties';
import { Preview } from './Runtime';
import { charts, names, shifted, span, types, type Basic } from './model';

function Versions({
  client,
  lang,
  doc,
  restore,
  close,
}: Basic & { doc: DesignerDocument; restore: (v: DesignerDocument) => void; close: () => void }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [page, turn] = useState(1);
  const rows = useLoad(
    () => client.designerVersions(doc.key, { offset: (page - 1) * 10, limit: 10 }),
    doc.key + page,
    lang,
  );
  const [history, read] = useState<DesignerDocument>();
  return (
    <Modal open onCancel={close} title={t('发布历史', 'Versions')} width={760} footer={null}>
      <LoadError request={rows} lang={lang} />
      <Table
        size="small"
        rowKey="version"
        dataSource={rows.data?.items}
        loading={rows.loading}
        scroll={{ x: 560 }}
        pagination={{
          pageSize: 10,
          current: page,
          hideOnSinglePage: true,
          total: rows.data?.total,
          onChange: turn,
        }}
        columns={[
          { title: t('版本', 'Version'), render: (_, v) => 'v' + v.version },
          { title: t('名称', 'Title'), dataIndex: 'title' },
          { title: t('发布时间', 'Published'), render: (_, v) => date(v.createdAt, lang) },
          {
            title: t('操作', 'Actions'),
            render: (_, v) => (
              <Flex wrap gap="small">
                <Button
                  size="small"
                  onClick={() =>
                    void task.run(async () =>
                      read(await client.designerGet(doc.key, { version: v.version })),
                    )
                  }
                >
                  {t('查看', 'View')}
                </Button>
                <Popconfirm
                  title={t(
                    '覆盖当前草稿？已发布内容保持不变。',
                    'Replace draft? The live version stays unchanged.',
                  )}
                  onConfirm={() =>
                    void task.run(async () =>
                      restore(
                        await client.designerChange(doc.key, {
                          revision: doc.revision,
                          action: 'restore',
                          version: v.version,
                        }),
                      ),
                    )
                  }
                >
                  <Button size="small" disabled={task.busy}>
                    {t('恢复草稿', 'Restore draft')}
                  </Button>
                </Popconfirm>
              </Flex>
            ),
          },
        ]}
      />
      {history && (
        <Typography.Paragraph>
          {history.title} ·{' '}
          {[
            ...(history.fields ?? []).map((x) => x.label),
            ...(history.charts ?? []).map((x) => x.title),
          ].join(' / ')}
        </Typography.Paragraph>
      )}
    </Modal>
  );
}

export function Editor({
  client,
  lang,
  catalog,
  source,
  close,
}: Basic & { catalog: DesignerCatalog; source: DesignerDocument; close: () => void }) {
  const [doc, write] = useState(source);
  const [saved, snapshot] = useState(source);
  const [current, select] = useState(0);
  const [preview, show] = useState<DesignerRendered>();
  const [history, versions] = useState(false);
  const t = tr(lang);
  const task = useAction(lang);
  const name = names(lang);
  const form = doc.kind === 'form';
  const dirty = JSON.stringify(doc) !== JSON.stringify(saved);
  const patch = (value: Partial<DesignerDocument>) => write({ ...doc, ...value });
  const fields = doc.fields ?? [];
  const panels = doc.charts ?? [];
  const items = form ? fields : panels;
  const count = items.length;
  function append(kind: string) {
    if (count >= (form ? 32 : 12)) return;
    let index = count + 1;
    const prefix = form ? 'field' : 'chart';
    while (items.some((x) => x.key === prefix + index)) index++;
    const key = prefix + index;
    if (form) {
      const row: DesignerField = {
        kind,
        key,
        label: name[kind],
        width: kind === 'rich' || kind === 'textarea' ? 3 : 1,
      };
      if (kind === 'formula') row.operator = '+';
      patch({ fields: [...fields, row] });
    } else {
      const chart: DesignerChart = {
        key,
        title: name[kind],
        source: '',
        kind,
        width: kind === 'metric' ? 1 : 3,
        aggregate: kind === 'note' ? '' : 'count',
      };
      patch({ charts: [...panels, chart] });
    }
    select(count);
  }
  function updateField(changes: Partial<DesignerField>) {
    const previous = fields[current].key;
    const next = fields.map((v, i) => {
      if (i === current) return { ...v, ...changes };
      const row = { ...v };
      if (changes.key !== undefined && previous)
        for (const dep of ['showIf', 'requireIf', 'left', 'right', 'parent'] as const) {
          if (v[dep] === previous) row[dep] = changes.key;
        }
      return row;
    });
    patch({ fields: next });
  }
  function move(from: number, to: number) {
    if (from < 0 || to < 0 || from >= count || to >= count) return;
    patch(form ? { fields: shifted(fields, from, to) } : { charts: shifted(panels, from, to) });
    select(to);
  }
  function remove(i: number) {
    patch(
      form ? { fields: fields.filter((_, j) => j !== i) } : { charts: panels.filter((_, j) => j !== i) },
    );
    select(Math.max(0, i - 1));
  }
  function commit(publish: boolean) {
    void task.run(
      async () => {
        const v = await client.designerSave(doc.key, { document: doc, publish });
        write(v);
        snapshot(v);
        if (publish) close();
      },
      publish ? t('已发布新版本', 'Version published') : t('草稿已保存', 'Draft saved'),
    );
  }
  const tools = { client, lang, catalog };
  const index = current < count ? current : 0;
  const keyOK = /^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$/.test(doc.key);
  const valid = keyOK && doc.title.trim() !== '';
  return (
    <div className="ds-stack">
      <Flex gap="small" wrap align="center">
        {dirty ? (
          <Popconfirm title={t('放弃未保存的修改？', 'Discard unsaved changes?')} onConfirm={close}>
            <Button>{t('返回列表', 'Back')}</Button>
          </Popconfirm>
        ) : (
          <Button onClick={close}>{t('返回列表', 'Back')}</Button>
        )}
        <Tag>
          {name[doc.kind]} · v{doc.version}
        </Tag>
        {dirty && <Tag color="warning">{t('未保存', 'Unsaved')}</Tag>}
        {doc.version > 0 && <Button onClick={() => versions(true)}>{t('发布历史', 'Versions')}</Button>}
        <Button className="ds-end" disabled={!valid || task.busy} onClick={() => commit(false)}>
          {t('保存草稿', 'Save draft')}
        </Button>
        <Button
          disabled={!valid || !count || task.busy}
          onClick={() => void task.run(async () => show(await client.designerPreview(doc)))}
        >
          {t('预览', 'Preview')}
        </Button>
        <Popconfirm
          title={t('按当前范围发布新版本？', 'Publish this version with the selected access?')}
          onConfirm={() => commit(true)}
        >
          <Button type="primary" disabled={!valid || !count || task.busy}>
            {t('发布版本', 'Publish version')}
          </Button>
        </Popconfirm>
      </Flex>
      <div className="ds-head">
        <Input
          placeholder={form ? t('表单名称', 'Form name') : t('报表名称', 'Report name')}
          maxLength={80}
          value={doc.title}
          onChange={(e) => patch({ title: e.target.value })}
        />
        <Input
          disabled={doc.revision > 0}
          maxLength={40}
          value={doc.key}
          placeholder={t('英文标识，如 request_form', 'Key, e.g. request_form')}
          onChange={(e) => patch({ key: e.target.value })}
        />
        <Input
          placeholder={t('用途说明（可选）', 'Description (optional)')}
          maxLength={480}
          value={doc.description ?? ''}
          onChange={(e) => patch({ description: e.target.value })}
        />
      </div>
      {doc.key && !keyOK && (
        <Alert
          type="warning"
          title={t(
            '标识使用小写字母和数字，单词以单个下划线分隔。',
            'Use lowercase letters and digits separated by single underscores.',
          )}
        />
      )}
      <details className="ds-panel">
        <summary>
          {t('访问与数据权限', 'Access and data scope')} ·{' '}
          {doc.viewers?.length ? t('指定角色', 'Shared') : t('仅设计者', 'Author only')}
        </summary>
        <div className="ds-head">
          <Roles
            {...tools}
            label={t('可查看角色', 'View roles')}
            value={doc.viewers}
            change={(viewers) => patch({ viewers })}
          />
          {form && (
            <Roles
              {...tools}
              label={t('可提交角色', 'Submit roles')}
              value={doc.submitters}
              change={(submitters) => patch({ submitters })}
            />
          )}
          <Roles
            {...tools}
            label={t('可导出角色', 'Export roles')}
            value={doc.exporters}
            change={(exporters) => patch({ exporters })}
          />
          {form && (
            <label>
              {t('提交记录范围', 'Submission visibility')}
              <Select
                className="yk-fit"
                value={doc.scope || 'self'}
                onChange={(scope) => patch({ scope })}
                options={[
                  { value: 'self', label: t('仅本人提交', 'My own submissions') },
                  { value: 'role', label: t('跟随角色数据范围', 'Current role data scope') },
                ]}
              />
            </label>
          )}
        </div>
        <Typography.Text type="secondary">
          {t(
            '提交和导出均需先有查看权限。分享报表不会放宽数据源权限。',
            'Submit and export also require view access. Sharing a report preserves source permissions.',
          )}
        </Typography.Text>
      </details>
      <div className="ds-layout">
        <section className="ds-panel">
          <div className="ds-caption">
            {form ? t('添加字段', 'Add field') : t('添加图表', 'Add chart')}
          </div>
          <Flex wrap gap="small">
            {(form ? types : charts).map((k) => (
              <Button size="small" key={k} disabled={count >= (form ? 32 : 12)} onClick={() => append(k)}>
                {name[k]}
              </Button>
            ))}
          </Flex>
          <Typography.Text type="secondary">
            {t(
              '拖动组件或使用箭头调整顺序。联动与计算只能引用前面的字段。',
              'Drag or use arrows to reorder. Dependencies must precede the current field.',
            )}
          </Typography.Text>
          <div className="ds-grid">
            {!count && (
              <div className="yk-wide">
                <Empty
                  description={t('点击上方按钮添加第一个组件', 'Choose a component above to start')}
                />
              </div>
            )}
            {items.map((row, i) => (
              <div
                key={i}
                style={span(row)}
                className={'ds-tile' + (index === i ? ' selected' : '')}
                draggable
                onDragStart={(e) => e.dataTransfer.setData('application/x-kit-position', String(i))}
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault();
                  const from = e.dataTransfer.getData('application/x-kit-position');
                  if (/^\d+$/.test(from)) move(Number(from), i);
                }}
              >
                <button className="ds-item" type="button" onClick={() => select(i)}>
                  <span>
                    {'label' in row ? row.label : row.title}
                    {'required' in row && row.required ? ' *' : ''}
                  </span>
                  <span>
                    {name[row.kind]} · {row.key}
                  </span>
                </button>
                <Flex gap="small" wrap>
                  <Button
                    size="small"
                    aria-label={t('前移', 'Earlier')}
                    onClick={() => move(i, i - 1)}
                    disabled={i === 0}
                  >
                    ←
                  </Button>
                  <Button
                    size="small"
                    aria-label={t('后移', 'Later')}
                    onClick={() => move(i, i + 1)}
                    disabled={i === count - 1}
                  >
                    →
                  </Button>
                  <Button size="small" type="text" danger onClick={() => remove(i)}>
                    {t('移除', 'Remove')}
                  </Button>
                </Flex>
              </div>
            ))}
          </div>
        </section>
        <section className="ds-panel">
          <div className="ds-caption">
            {count
              ? name[items[index].kind] + ' · ' + t('属性', 'Properties')
              : t('组件属性', 'Component settings')}
          </div>
          {!count ? (
            <Typography.Text type="secondary">
              {t('选择组件后在此配置。', 'Select a component to edit it.')}
            </Typography.Text>
          ) : form ? (
            <FieldProperties
              {...tools}
              key={index}
              field={fields[index]}
              before={fields.slice(0, index)}
              change={updateField}
            />
          ) : (
            <ChartProperties
              {...tools}
              key={index}
              chart={panels[index]}
              change={(next) =>
                patch({ charts: panels.map((v, i) => (i === index ? { ...v, ...next } : v)) })
              }
            />
          )}
        </section>
      </div>
      {preview && <Preview client={client} lang={lang} view={preview} close={() => show(undefined)} />}
      {history && (
        <Versions
          client={client}
          lang={lang}
          doc={doc}
          close={() => versions(false)}
          restore={(v) => {
            select(0);
            versions(false);
            write(v);
            snapshot(v);
          }}
        />
      )}
    </div>
  );
}
