import DownOutlined from '@ant-design/icons/DownOutlined';
import PlusOutlined from '@ant-design/icons/PlusOutlined';
import RightOutlined from '@ant-design/icons/RightOutlined';
import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Radio,
  Select,
  Switch,
  Tag,
  TreeSelect,
} from 'antd';
import { useMemo, useState } from 'react';
import type { Menu, Menus } from '../../../sdk/typescript/src';
import type { Common } from './shared';
import { permissionName } from './labels';
import {
  entryKey,
  keyRules,
  LoadError,
  namedRules,
  Rows,
  tr,
  useAction,
  useLoad,
} from './shared';

const maxDepth = 16;
type Row = Menu & {
  level: number;
  hasChildren: boolean;
  parentDisabled: boolean;
};
function hierarchy(entries: Menu[]) {
  const children = new Map<string, Menu[]>();
  for (const entry of entries) {
    if (!children.has(entry.parent)) children.set(entry.parent, []);
    children.get(entry.parent)!.push(entry);
  }
  const rows: Row[] = [];
  const add = (parent: string, level: number, parentDisabled = false) => {
    if (level >= maxDepth) return;
    for (const entry of children.get(parent) || []) {
      rows.push({
        ...entry,
        level,
        parentDisabled,
        hasChildren: children.has(entry.key),
      });
      add(entry.key, level + 1, parentDisabled || !entry.enabled);
    }
  };
  add('', 0);
  return rows;
}
type Props = Common & { page: 'menus' | 'units' };
type Draft = { item?: Row; parent: string };
function EditEntry({
  props,
  draft,
  rows,
  refs,
  close,
  done,
}: {
  props: Props;
  draft: Draft;
  rows: Row[];
  refs: Menus;
  close(): void;
  done(parent: string): void;
}) {
  const { lang, page, client } = props;
  const t = tr(lang);
  const units = page === 'units';
  const { item } = draft;
  const [form] = Form.useForm();
  const [key] = useState(() => item?.key || entryKey(units ? 'unit' : 'menu'));
  const [advanced, expand] = useState(false);
  const enabled = Form.useWatch('enabled', form) ?? item?.enabled ?? true;
  const locked = !!item && refs.protected.includes(item.key);
  const builtin = !!item && refs.builtins.includes(item.key);
  const startKind = units || (item && !item.component) ? 'group' : 'page';
  const group = (Form.useWatch('kind', form) ?? startKind) === 'group';
  const selected = Form.useWatch('component', form) ?? item?.component;
  const component = refs.components.find((c) => c.key === selected);
  const { run, busy } = useAction(lang);
  const pageNames = refs.components.map((c) => {
    const page = rows.find((r) => r.component === c.key && r.path === c.path);
    const title = (lang === 'en-US' && page?.titleEn) || page?.title || c.key;
    return { key: c.key, title, page };
  });
  const pageOptions = pageNames.map(({ key, title, page }) => {
    if (!page || pageNames.filter((p) => p.title === title).length === 1)
      return { value: key, label: title };
    const parent = rows.find((r) => r.key === page.parent);
    const prefix =
      (lang === 'en-US' && parent?.titleEn) || parent?.title || page.path;
    return { value: key, label: prefix + ' / ' + title };
  });
  const forbidden = new Set<string>();
  if (item)
    for (const row of rows)
      if (row.key === item.key || forbidden.has(row.parent))
        forbidden.add(row.key);
  const parents = rows.filter((r) => !r.component && !forbidden.has(r.key));
  // 移动目录时也要给最深的子菜单留出层级。
  const height = item
    ? rows.reduce(
        (h, r) =>
          forbidden.has(r.key) ? Math.max(h, r.level - item.level + 1) : h,
        1,
      )
    : 1;
  const blocked = (r: Row) =>
    !r.enabled || r.parentDisabled || r.level + 1 + height > maxDepth;
  const nextPosition = (parent: string) =>
    Math.min(
      99999,
      rows.reduce(
        (last, r) => (r.parent === parent ? Math.max(last, r.position) : last),
        0,
      ) + 10,
    );
  const [ordered, setOrdered] = useState(!!item);
  const save = (v: Menu) =>
    run(async () => {
      const base = {
        key: v.key || key,
        parent: v.parent || '',
        position: v.position,
        revision: item?.revision ?? 0,
        enabled: v.enabled,
      };
      if (units)
        await client.saveUnit(base.key, { ...base, name: v.title.trim() });
      else
        await client.saveMenu(base.key, {
          ...base,
          title: v.title.trim(),
          titleEn: v.titleEn?.trim() || '',
          path: group ? '' : v.path?.trim() || '/pages/' + base.key,
          component: group ? '' : v.component,
          permission: component?.permission || 'session',
        });
      close();
      done(base.parent);
    }, t('已保存', 'Saved'));
  const title = units
    ? item
      ? t('编辑部门', 'Edit department')
      : t('新建部门', 'New department')
    : item
    ? t('编辑菜单', 'Edit menu')
    : t('新建菜单', 'New menu');
  return (
    <Modal
      open
      title={title}
      onCancel={close}
      confirmLoading={busy}
      width={556}
      okText={t('保存', 'Save')}
      okButtonProps={{ form: 'yk-directory', htmlType: 'submit' }}
    >
      <Form
        id="yk-directory"
        disabled={busy}
        layout="vertical"
        form={form}
        initialValues={{
          ...(item || { enabled: true, position: nextPosition(draft.parent) }),
          parent: draft.parent || undefined,
          kind: startKind,
        }}
        onValuesChange={(change) => {
          if ('position' in change) setOrdered(true);
          if ('parent' in change && !ordered)
            form.setFieldValue('position', nextPosition(change.parent || ''));
        }}
        onFinish={save}
        onFinishFailed={({ errorFields }) => {
          if (
            errorFields.some((f) =>
              ['path', 'key', 'titleEn', 'position'].includes(
                String(f.name[0]),
              ),
            )
          )
            expand(true);
        }}
      >
        {!units && (
          <Form.Item name="kind" label={t('菜单类型', 'Type')}>
            <Radio.Group
              disabled={builtin || item?.hasChildren}
              options={[
                { value: 'page', label: t('页面', 'Page') },
                { value: 'group', label: t('目录', 'Group') },
              ]}
            />
          </Form.Item>
        )}
        <div className="yk-dialog-grid">
          <Form.Item
            name="title"
            label={
              units
                ? t('部门名称', 'Department name')
                : t('菜单名称', 'Menu title')
            }
            rules={namedRules}
          >
            <Input maxLength={64} />
          </Form.Item>
          {!(units && locked) && (
            <Form.Item
              name="parent"
              label={
                units
                  ? t('上级部门', 'Parent department')
                  : t('上级目录', 'Parent group')
              }
              dependencies={['enabled']}
              rules={[
                { required: units },
                ({ getFieldValue }) => ({
                  validator(_, key) {
                    const parent = parents.find((p) => p.key === key);
                    if (parent && blocked(parent) && getFieldValue('enabled'))
                      return Promise.reject(
                        new Error(
                          t('请改选可用的上级', 'Choose an active parent'),
                        ),
                      );
                    return Promise.resolve();
                  },
                }),
              ]}
            >
              <TreeSelect
                showSearch={{ treeNodeFilterProp: 'title' }}
                disabled={locked}
                allowClear={!units}
                placeholder={t('顶层', 'Top level')}
                treeLine
                treeDefaultExpandAll
                treeDataSimpleMode={{ id: 'value', pId: 'parent', rootPId: '' }}
                treeData={parents.map((r) => ({
                  value: r.key,
                  parent: r.parent,
                  disabled: blocked(r),
                  title: (lang === 'en-US' && r.titleEn) || r.title,
                }))}
              />
            </Form.Item>
          )}
          {!units && !group && (
            <>
              <Form.Item
                name="component"
                label={t('打开页面', 'Page')}
                rules={[
                  {
                    required: true,
                    message: t('请选择要打开的页面', 'Choose a page'),
                  },
                ]}
              >
                <Select
                  showSearch={{ optionFilterProp: 'label' }}
                  disabled={builtin}
                  placeholder={t('选择页面', 'Choose a page')}
                  options={pageOptions}
                />
              </Form.Item>
            </>
          )}
          <Form.Item
            name="enabled"
            label={t('启用', 'Enabled')}
            valuePropName="checked"
          >
            <Switch disabled={locked} />
          </Form.Item>
        </div>
        {item?.enabled && !enabled && !units && (
          <p className="yk-change" role="status">
            {item.hasChildren
              ? t(
                  '停用后，所有人都看不到此目录和下级菜单。',
                  'This folder and all its entries will be hidden for everyone.',
                )
              : t(
                  '停用后，所有人都看不到此菜单。',
                  'This menu will be hidden for everyone.',
                )}
          </p>
        )}
        {!units && !group && component && (
          <div className="yk-menu-preview">
            {t('访问权限', 'Access')} ·{' '}
            {permissionName(props, component.permission)}
          </div>
        )}
        <details
          className="yk-extra"
          open={advanced}
          onToggle={(e) => expand(e.currentTarget.open)}
        >
          <summary>{t('更多设置', 'More options')}</summary>
          <div className="yk-dialog-grid">
            <Form.Item
              name="position"
              label={t('排序', 'Order')}
              rules={[{ required: true }]}
            >
              <InputNumber min={0} max={99999} precision={0} />
            </Form.Item>
            <Form.Item
              name="key"
              label={
                units
                  ? t('部门编号', 'Department ID')
                  : t('菜单编号', 'Menu ID')
              }
              rules={keyRules(lang)}
            >
              <Input
                maxLength={63}
                disabled={!!item}
                placeholder={t('留空自动生成', 'Generated if blank')}
              />
            </Form.Item>
            {!units && (
              <Form.Item name="titleEn" label={t('英文名称', 'English title')}>
                <Input maxLength={96} />
              </Form.Item>
            )}
            {!units && !group && (
              <Form.Item
                name="path"
                label={t('页面地址', 'Page URL')}
                rules={
                  builtin
                    ? []
                    : [
                        {
                          required: !!item?.path,
                          pattern:
                            /^\/pages\/[a-z][a-z0-9_-]*(\/[a-z][a-z0-9_-]*)*$/,
                          message: t(
                            '以 /pages/ 开头，如 /pages/team',
                            'Use a path such as /pages/team',
                          ),
                        },
                      ]
                }
              >
                <Input
                  maxLength={144}
                  disabled={builtin}
                  placeholder={t('留空自动生成', 'Generated if blank')}
                />
              </Form.Item>
            )}
          </div>
        </details>
      </Form>
    </Modal>
  );
}

export function Directory(props: Props) {
  const { client, lang, page, can } = props;
  const units = page === 'units';
  const t = tr(lang);
  const writable = units ? can('units.write') : can('owner');
  const [editing, edit] = useState<Draft>();
  const [foldedKeys, setFolded] = useState<string[]>();
  const [keyword, filter] = useState('');
  const { run, busy } = useAction(lang);
  const list = useLoad(
    async (): Promise<Menus> => {
      if (!units) return client.menus();
      const result = await client.units();
      return {
        items: result.items.map((u) => ({
          ...u,
          title: u.name,
          titleEn: '',
          component: '',
          path: '',
          permission: '',
        })),
        builtins: ['root'],
        protected: ['root'],
        components: [],
      };
    },
    page,
    lang,
  );
  const rows = useMemo(() => hierarchy(list.data?.items || []), [list.data]);
  const folders = rows.filter((r) => r.hasChildren).map((r) => r.key);
  const folded = foldedKeys ?? (rows.length > 20 ? folders : []);
  const term = keyword.trim().toLowerCase();
  const hits = new Set<string>();
  if (term) {
    for (const row of [...rows].reverse()) {
      if (
        hits.has(row.key) ||
        [row.title, row.titleEn, row.key, row.path].some((v) =>
          v.toLowerCase().includes(term),
        )
      ) {
        hits.add(row.key);
        hits.add(row.parent);
      }
    }
  }
  const invisible = new Set<string>();
  const shown = rows.filter((row) => {
    if (term) return hits.has(row.key);
    if (folded.includes(row.key) || invisible.has(row.parent))
      invisible.add(row.key);
    return !invisible.has(row.parent);
  });
  const changed = (parent?: string) => {
    if (parent !== undefined) {
      const path = new Set([parent]);
      for (const r of [...rows].reverse())
        if (path.has(r.key)) path.add(r.parent);
      setFolded(folded.filter((key) => !path.has(key)));
      filter('');
    }
    list.reload();
    if (!units) props.onMenusChanged?.();
  };
  const first = units ? 'root' : '';
  const create = units
    ? t('新建部门', 'New department')
    : t('新建菜单', 'New menu');
  const actions = (r: Row) =>
    writable ? (
      <div className="yk-actions">
        <Button type="link" onClick={() => edit({ item: r, parent: r.parent })}>
          {t('编辑', 'Edit')}
        </Button>
        {!r.component &&
          r.enabled &&
          !r.parentDisabled &&
          r.level + 1 < maxDepth && (
            <Button type="link" onClick={() => edit({ parent: r.key })}>
              {units
                ? t('添加子部门', 'Add department')
                : t('添加子菜单', 'Add entry')}
            </Button>
          )}
        {!r.hasChildren && !list.data?.builtins.includes(r.key) && (
          <Popconfirm
            title={t(
              '删除「' + r.title + '」？',
              'Delete “' + (r.titleEn || r.title) + '”?',
            )}
            okText={t('删除', 'Delete')}
            onConfirm={() =>
              run(async () => {
                if (units)
                  await client.deleteUnit(r.key, { revision: r.revision });
                else await client.deleteMenu(r.key, { revision: r.revision });
                changed();
              })
            }
          >
            <Button type="link" danger disabled={busy}>
              {t('删除', 'Delete')}
            </Button>
          </Popconfirm>
        )}
      </div>
    ) : null;
  const label = (r: Row) => (
    <div
      style={{ paddingInlineStart: Math.min(r.level, 5) * 14 }}
      className="yk-tree"
    >
      {r.hasChildren && !term ? (
        <Button
          type="text"
          size="small"
          aria-label={t(
            (folded.includes(r.key) ? '展开' : '收起') + r.title,
            (folded.includes(r.key) ? 'Expand ' : 'Collapse ') +
              (r.titleEn || r.title),
          )}
          aria-expanded={!folded.includes(r.key)}
          icon={folded.includes(r.key) ? <RightOutlined /> : <DownOutlined />}
          onClick={() =>
            setFolded(
              folded.includes(r.key)
                ? folded.filter((x) => x !== r.key)
                : [...folded, r.key],
            )
          }
        />
      ) : null}
      <span title={r.path || r.key}>
        {(lang === 'en-US' && r.titleEn) || r.title}
      </span>
    </div>
  );
  const status = (r: Row) => (
    <Tag color={r.enabled && !r.parentDisabled ? 'success' : 'default'}>
      {!r.enabled
        ? t('已停用', 'Disabled')
        : r.parentDisabled
        ? t('上级已停用', 'Parent disabled')
        : t('已启用', 'Enabled')}
    </Tag>
  );
  return (
    <div className="yk-panel">
      <div className="yk-toolbar">
        <Input
          allowClear
          maxLength={100}
          placeholder={
            units
              ? t('搜索部门', 'Find department')
              : t('搜索菜单或地址', 'Find menu or path')
          }
          aria-label={t('搜索', 'Search')}
          value={keyword}
          onChange={(e) => filter(e.target.value)}
        />
        <Button
          disabled={!!term || folders.length === 0}
          onClick={() => setFolded(folded.length ? [] : folders)}
        >
          {folded.length
            ? t('全部展开', 'Expand all')
            : t('全部收起', 'Collapse all')}
        </Button>
        {writable && (
          <Button
            type="primary"
            icon={<PlusOutlined />}
            disabled={!list.data}
            className="yk-end"
            onClick={() => edit({ parent: first })}
          >
            {create}
          </Button>
        )}
      </div>
      <LoadError request={list} lang={lang} />
      <Rows<Row>
        rowKey={(r) => r.key}
        rows={shown}
        loading={list.loading}
        width={units ? 616 : 752}
        lang={lang}
        columns={[
          {
            title: units ? t('部门', 'Department') : t('菜单', 'Menu'),
            render: (_, r) => label(r),
            width: 226,
          },
          ...(units
            ? []
            : [
                {
                  key: 'directory.access',
                  title: t('访问权限', 'Access'),
                  render: (_: unknown, r: Row) =>
                    r.component ? (
                      <span title={r.permission}>
                        {permissionName(props, r.permission)}
                      </span>
                    ) : (
                      t('目录', 'Folder')
                    ),
                },
              ]),
          {
            key: 'directory.position',
            title: t('排序', 'Order'),
            dataIndex: 'position',
            width: 70,
          },
          {
            key: 'directory.state',
            title: t('状态', 'Status'),
            render: (_, r) => status(r),
            width: lang === 'zh-CN' ? 112 : 148,
          },
          ...(writable
            ? [
                {
                  title: t('操作', 'Actions'),
                  width: 192,
                  render: (_: unknown, r: Row) => actions(r),
                },
              ]
            : []),
        ]}
        compact={(r) => (
          <>
            <div className="yk-split">
              {label(r)}
              {status(r)}
            </div>
            {r.path && (
              <div className="yk-muted">
                {permissionName(props, r.permission)}
              </div>
            )}
            {actions(r)}
          </>
        )}
      />
      {editing && list.data && (
        <EditEntry
          props={props}
          draft={editing}
          rows={rows}
          refs={list.data}
          close={() => edit(undefined)}
          done={changed}
        />
      )}
    </div>
  );
}
