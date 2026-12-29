import { useState } from 'react';
import {
  Button,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
} from 'antd';
import type {
  Config,
  ConfigRecord,
  ConfigDiff,
  DictNode,
} from '../../../../sdk/typescript/src';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
type Props = Pick<FeatureProps, 'client' | 'lang'>;
export function History({
  client,
  lang,
  row,
  refresh,
}: Props & { row?: Config; refresh: () => void }) {
  const t = tr(lang);
  const [page, move] = useState(1),
    [kind, filter] = useState(row?.kind),
    [detail, show] = useState<ConfigDiff>();
  const input = {
    key: row?.key,
    kind,
    limit: pageSize,
    offset: (page - 1) * pageSize,
  };
  const q = useLoad(
    () => client.configHistory(input),
    JSON.stringify(input),
    lang
  );
  const { run, busy } = useAction(lang);
  const title: Record<string, string> = {
    site: t('站点', 'Site'),
    dictionary: t('字典', 'Dictionary'),
    parameter: t('参数', 'Parameter'),
    setting: t('设置', 'Setting'),
  };
  const actions: Record<string, string> = {
    SaveSiteControls: t('调整站点', 'Update site'),
    SaveDictionaryTree: t('调整层级', 'Edit tree'),
    SaveConfig: t('保存', 'Save'),
    DeleteConfig: t('删除', 'Delete'),
    RestoreConfig: t('恢复', 'Restore'),
  };
  const view = (v: ConfigRecord) => (
    <Button
      type="link"
      onClick={() => void run(async () => show(await client.configDiff(v.id)))}
    >
      {t('对比', 'Compare')}
    </Button>
  );
  const compare = (v: ConfigDiff, side: 'before' | 'after') => {
    const raw = v[side];
    return (
      <section key={side}>
        <div className="yk-split">
          <span>
            {side === 'before' ? t('变更前', 'Before') : t('变更后', 'After')}
          </span>
          {raw !== null && (
            <Popconfirm
              title={t(
                '恢复所选内容并新增一条记录？',
                'Restore this version as a new revision?'
              )}
              onConfirm={() =>
                run(async () => {
                  await client.restoreConfig(v.record.id, {
                    side,
                    revision: v.current,
                  });
                  show(undefined);
                  q.reload();
                  refresh();
                }, t('已恢复', 'Restored'))
              }
            >
              <Button type="link">{t('恢复此版', 'Restore')}</Button>
            </Popconfirm>
          )}
        </div>
        <pre
          style={{
            maxHeight: '50dvh',
            whiteSpace: 'pre-wrap',
            overflowWrap: 'anywhere',
            overflowY: 'auto',
          }}
        >
          {raw === null
            ? '—'
            : JSON.stringify(
                raw,
                (k, v) =>
                  k === 'logo' && v ? t('已设置图标', 'Image set') : v,
                2
              )}
        </pre>
      </section>
    );
  };
  return (
    <>
      {!row && (
        <div className="yk-toolbar">
          <Select
            style={{ minWidth: 160 }}
            allowClear
            value={kind}
            onChange={(v) => {
              filter(v);
              move(1);
            }}
            placeholder={t('全部类型', 'All types')}
            options={Object.entries(title).map(([value, label]) => ({
              value,
              label,
            }))}
          />
        </div>
      )}
      <LoadError request={q} lang={lang} />
      <Rows<ConfigRecord>
        lang={lang}
        rowKey={(v) => v.id}
        rows={q.data?.items}
        total={q.data?.total}
        loading={q.loading || busy}
        page={page}
        onChange={move}
        width={610}
        columns={[
          {
            title: t('项目', 'Item'),
            render: (_, v) => title[v.kind] + ' · ' + v.key,
          },
          { title: t('版本', 'Version'), dataIndex: 'revision' },
          {
            title: t('变更', 'Change'),
            render: (_, v) => actions[v.action] || v.action,
          },
          { title: t('操作人', 'By'), dataIndex: 'editor' },
          { title: t('时间', 'Time'), render: (_, v) => date(v.time, lang) },
          { title: '', render: (_, v) => view(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {title[v.kind]} · {v.key} #{v.revision} {view(v)}
            </div>
            <div>
              {actions[v.action]} · {v.editor} · {date(v.time, lang)}
            </div>
          </>
        )}
      />
      {detail && (
        <Modal
          open
          title={t('版本对比', 'Compare versions') + ' · ' + detail.record.key}
          onCancel={() => show(undefined)}
          width={840}
          footer={null}
        >
          <div className="yk-fields">
            {compare(detail, 'before')}
            {compare(detail, 'after')}
          </div>
        </Modal>
      )}
    </>
  );
}
export function ConfigTools({
  client,
  lang,
  row,
  can,
  refresh,
  session,
}: Props &
  Pick<FeatureProps, 'can' | 'session'> & {
    row: Config;
    refresh: () => void;
  }) {
  const t = tr(lang);
  const [panel, open] = useState('');
  return (
    <>
      {row.kind === 'dictionary' && can('settings.write') && (
        <Button size="small" onClick={() => open('tree')}>
          {t('层级', 'Tree')}
        </Button>
      )}
      {session.owner && (
        <Button size="small" onClick={() => open('history')}>
          {t('历史', 'History')}
        </Button>
      )}
      {panel && (
        <Drawer
          size={820}
          open
          title={
            row.key +
            ' · ' +
            (panel === 'history'
              ? t('变更历史', 'History')
              : t('字典层级', 'Dictionary tree'))
          }
          onClose={() => open('')}
        >
          {panel === 'history' ? (
            <History client={client} lang={lang} row={row} refresh={refresh} />
          ) : (
            <TreeEditor
              client={client}
              lang={lang}
              row={row}
              close={() => {
                open('');
                refresh();
              }}
            />
          )}
        </Drawer>
      )}
    </>
  );
}
function TreeEditor({
  client,
  lang,
  row,
  close,
}: Props & { row: Config; close: () => void }) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const data = useLoad(() => client.dictionaryTree(row.key), row.key, lang);
  const [pending, set] = useState<DictNode[]>();
  const [current, choose] = useState<DictNode>();
  const nodes = pending || data.data?.nodes || [];
  const descend = (candidate: string, ancestor: string) => {
    const seen = new Set<string>();
    while (candidate) {
      if (candidate === ancestor || seen.has(candidate)) return true;
      seen.add(candidate);
      candidate = nodes.find((n) => n.key === candidate)?.parent || '';
    }
    return false;
  };
  const sorted = (
    parent: string
  ): Array<DictNode & { children?: DictNode[] }> =>
    nodes
      .filter((v) => v.parent === parent)
      .sort((a, b) => a.position - b.position)
      .map((v) => {
        const children = sorted(v.key);
        return children.length ? { ...v, children } : v;
      });
  const add = () =>
    choose({
      key: '',
      label: '',
      parent: '',
      position: nodes.length + 1,
      enabled: true,
    });
  return (
    <>
      <LoadError request={data} lang={lang} />
      <div className="yk-toolbar">
        <Button type="primary" onClick={add} disabled={!data.data}>
          {t('新增选项', 'New option')}
        </Button>
        <Button
          disabled={!pending || !data.data}
          loading={busy}
          onClick={() =>
            void run(async () => {
              await client.saveDictionaryTree(row.key, {
                nodes,
                revision: data.data!.revision,
              });
              close();
            }, t('层级已保存', 'Tree saved'))
          }
        >
          {t('保存层级', 'Save tree')}
        </Button>
      </div>
      <Table<DictNode>
        rowKey="key"
        dataSource={sorted('')}
        loading={data.loading}
        pagination={false}
        size="middle"
        scroll={{ x: 520 }}
        columns={[
          { title: t('选项', 'Option'), dataIndex: 'label' },
          { title: t('标识', 'Key'), dataIndex: 'key' },
          { title: t('排序', 'Order'), dataIndex: 'position', width: 74 },
          {
            title: t('启用', 'Enabled'),
            width: 80,
            render: (_, v) => (
              <Switch
                checked={v.enabled}
                aria-label={v.label}
                onChange={(enabled) =>
                  set(
                    nodes.map((n) => (n.key === v.key ? { ...n, enabled } : n))
                  )
                }
              />
            ),
          },
          {
            title: t('操作', 'Actions'),
            render: (_, v) => (
              <Space size={0}>
                <Button
                  type="link"
                  onClick={() => choose(nodes.find((n) => n.key === v.key))}
                >
                  {t('编辑', 'Edit')}
                </Button>
                <Button
                  type="link"
                  danger
                  disabled={
                    nodes.length === 1 || nodes.some((n) => n.parent === v.key)
                  }
                  onClick={() => set(nodes.filter((n) => n.key !== v.key))}
                >
                  {t('移除', 'Remove')}
                </Button>
              </Space>
            ),
          },
        ]}
      />
      {current && (
        <Modal
          title={t('字典选项', 'Dictionary option')}
          open
          onCancel={() => choose(undefined)}
          footer={null}
        >
          <Form
            layout="vertical"
            initialValues={current}
            onFinish={(v) => {
              const next = { ...current, ...v, parent: v.parent || '' };
              set(
                current.key
                  ? nodes.map((n) => (n.key === current.key ? next : n))
                  : [...nodes, next]
              );
              choose(undefined);
            }}
          >
            <Form.Item
              label={t('标识', 'Key')}
              name="key"
              rules={[
                { required: true, pattern: /^[a-z][a-z0-9_-]{0,62}$/ },
                {
                  validator: (_, v) =>
                    current.key || !nodes.some((n) => n.key === v)
                      ? Promise.resolve()
                      : Promise.reject(
                          new Error(t('标识已存在', 'Already exists'))
                        ),
                },
              ]}
            >
              <Input disabled={!!current.key} />
            </Form.Item>
            <Form.Item
              label={t('显示名称', 'Label')}
              name="label"
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={128} />
            </Form.Item>
            <Form.Item label={t('上级', 'Parent')} name="parent">
              <Select
                allowClear
                options={[
                  { value: '', label: t('顶层', 'Root') },
                  ...nodes
                    .filter((n) => !current.key || !descend(n.key, current.key))
                    .map((n) => ({ value: n.key, label: n.label })),
                ]}
              />
            </Form.Item>
            <Form.Item
              label={t('排序', 'Order')}
              name="position"
              rules={[{ required: true }]}
            >
              <InputNumber min={0} precision={0} max={99999} />
            </Form.Item>
            <Button htmlType="submit" type="primary">
              {t('确认', 'Apply')}
            </Button>
          </Form>
        </Modal>
      )}
    </>
  );
}
