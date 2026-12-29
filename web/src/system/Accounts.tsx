import {
  Button,
  Checkbox,
  DatePicker,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Switch,
  Tag,
} from 'antd';
import PlusOutlined from '@ant-design/icons/PlusOutlined';
import ReloadOutlined from '@ant-design/icons/ReloadOutlined';
import { useEffect, useMemo, useState } from 'react';
import { newKey } from '../../../sdk/typescript/src';
import type { Audit as Event, Role, User } from '../../../sdk/typescript/src';
import {
  allRoles,
  date,
  Identifier,
  keyRules,
  LoadError,
  namedRules,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from './shared';
import type { Common } from './shared';

function roleLabel(c: Common, role: string, raw?: string) {
  const t = tr(c.lang);
  const labels: Record<string, string> = {
    admin: t('管理员', 'Administrator'),
    user: t('普通用户', 'Member'),
    operator: t('部门管理员', 'Department manager'),
  };
  if (c.labels && Object.hasOwn(c.labels, role)) return c.labels[role];
  return Object.hasOwn(labels, role) ? labels[role] : raw || role;
}

function AccountEditor({
  c,
  item,
  close,
  refresh,
}: {
  c: Common;
  item: User | null;
  close(): void;
  refresh(): void;
}) {
  const { client, lang, can } = c;
  const t = tr(lang);
  const owner = can('owner');
  const { busy, run } = useAction(lang);
  const refs = useLoad(
    async () =>
      owner
        ? Promise.all([allRoles(client), client.units()] as const)
        : undefined,
    'roles',
    lang,
  );
  const [operation, setOperation] = useState(() => newKey());
  const formId = 'yk-access';
  const ok = async (v: {
    name: string;
    phone: string;
    email?: string;
    role: string;
    unit?: string;
    enabled: boolean;
  }) => {
    await run(
      async () => {
        if (!item)
          await client.createUser(
            {
              name: v.name.trim(),
              phone: v.phone.trim(),
              role: v.role,
              unit: v.unit || '',
              email: v.email?.trim(),
            },
            operation,
          );
        else if (owner)
          await client.changeAccess(item.id, {
            revision: item.revision,
            role: v.role,
            unit: v.unit || '',
            disabled: !v.enabled,
          });
        else if (c.users?.toggleLogin)
          await c.users.toggleLogin(item, v.enabled);
        else return;
        close();
        refresh();
      },
      t('账号已保存', 'Account saved'),
    );
  };
  return (
    <Modal
      open
      destroyOnHidden
      title={item ? t('编辑权限', 'Edit access') : t('新建用户', 'Create user')}
      mask={{ closable: !busy }}
      onCancel={close}
      cancelButtonProps={{ disabled: busy }}
      okText={
        item
          ? t('保存并撤销旧会话', 'Save and revoke sessions')
          : t('创建用户', 'Create user')
      }
      okButtonProps={{
        htmlType: 'submit',
        form: formId,
        disabled: owner && !refs.data,
      }}
      confirmLoading={busy}
    >
      <LoadError request={refs} lang={lang} />
      {item && (
        <p className="yk-change">
          {item.name} · {item.phone}
        </p>
      )}
      <Form
        id={formId}
        layout="vertical"
        initialValues={{
          role: item?.role || 'user',
          unit: item?.unit || undefined,
          enabled: !item?.disabled,
        }}
        disabled={busy}
        onValuesChange={() => setOperation(newKey())}
        onFinish={ok}
      >
        {!item && (
          <>
            <Form.Item
              name="name"
              label={t('用户名称', 'Display name')}
              rules={namedRules}
            >
              <Input maxLength={64} />
            </Form.Item>
            <Form.Item
              name="phone"
              label={t('手机号', 'Phone number')}
              rules={[
                {
                  required: true,
                  pattern: /^1[3-9]\d{9}$/,
                  message: t('请输入有效手机号', 'Enter a valid mobile number'),
                },
              ]}
            >
              <Input inputMode="tel" autoComplete="off" maxLength={11} />
            </Form.Item>
            <Form.Item
              name="email"
              label={t('邮箱', 'Email')}
              rules={[{ type: 'email' }]}
            >
              <Input type="email" maxLength={150} />
            </Form.Item>
          </>
        )}
        {owner && (
          <>
            <Form.Item
              name="role"
              label={t('角色', 'Role')}
              rules={[{ required: true }]}
            >
              <Select
                loading={refs.loading}
                showSearch={{ optionFilterProp: 'label' }}
                options={refs.data?.[0].map((r) => ({
                  value: r.key,
                  label: roleLabel(c, r.key, r.name),
                }))}
              />
            </Form.Item>
            <Form.Item name="unit" label={t('所属部门', 'Department')}>
              <Select
                allowClear
                showSearch={{ optionFilterProp: 'label' }}
                placeholder={t('未分配', 'Unassigned')}
                options={refs.data?.[1].items
                  .filter((u) => u.enabled)
                  .map((u) => ({
                    value: u.key,
                    label: u.name + ' · ' + u.key,
                  }))}
              />
            </Form.Item>
          </>
        )}
        {item && (
          <Form.Item
            name="enabled"
            valuePropName="checked"
            label={t('允许登录', 'Allow sign-in')}
          >
            <Switch />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
export function Users(c: Common) {
  const { client, lang, can, users } = c;
  const t = tr(lang);
  const [page, setPage] = useState(1);
  const [search, setSearch] = useState(users?.keyword || users?.filter || '');
  const [draft, setDraft] = useState(search);
  const [item, edit] = useState<User | null>();
  useEffect(() => {
    const value = users?.keyword || users?.filter || '';
    setSearch(value);
    setDraft(value);
    setPage(1);
  }, [users?.filter, users?.keyword]);
  const exact = users?.filter && search === users.filter;
  const list = useLoad(
    () =>
      client.users({
        userId: exact ? search : undefined,
        keyword: exact ? undefined : search || undefined,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    JSON.stringify([exact, search, page]),
    lang,
  );
  const searchFor = (value: string) => {
    const id = value.trim();
    setPage(1);
    setSearch(id);
    setDraft(id);
    users?.onFilter?.(id);
  };
  const id = (row: User) =>
    users?.id?.(row) ?? <Identifier lang={lang} value={row.id} />;
  const account = (row: User) => (
    <>
      <div title={row.name} className="yk-title-text">
        {row.name}
      </div>
      <div className="yk-muted">{row.phone}</div>
    </>
  );
  const role = (row: User) =>
    row.owner ? t('部署管理员', 'Owner') : roleLabel(c, row.role, row.roleName);
  const state = (row: User) => (
    <Tag color={row.disabled ? 'default' : 'success'}>
      {row.disabled ? t('已停用', 'Disabled') : t('正常', 'Active')}
    </Tag>
  );
  const actions = (row: User) => {
    const allowed =
      !row.owner &&
      row.id !== c.userId &&
      (can('owner') || (!!users?.toggleLogin && row.role === 'user'));
    const custom = users?.actions?.(row);
    return allowed || custom ? (
      <div className="yk-actions">
        {custom}
        {allowed && (
          <Button type="link" onClick={() => edit(row)}>
            {t('编辑权限', 'Edit access')}
          </Button>
        )}
      </div>
    ) : null;
  };
  const showActions = can('owner') || !!users?.actions || !!users?.toggleLogin;
  return (
    <div className="yk-panel">
      <div className="yk-toolbar">
        <Input.Search
          aria-label={t('搜索用户', 'Find user')}
          allowClear
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onSearch={searchFor}
          maxLength={64}
          placeholder={t('姓名、账号或用户 ID', 'Name, account or user ID')}
        />
        <Button
          icon={<ReloadOutlined />}
          aria-label={t('刷新', 'Refresh')}
          onClick={list.reload}
        />
        {can('owner') && (
          <Button
            className="yk-end"
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => edit(null)}
          >
            {t('新建用户', 'New user')}
          </Button>
        )}
      </div>
      <LoadError request={list} lang={lang} />
      <Rows<User>
        lang={lang}
        rowKey={(u) => u.id}
        width={showActions ? 1000 : 790}
        page={page}
        onChange={setPage}
        total={list.data?.total}
        rows={list.data?.items}
        loading={list.loading}
        columns={[
          {
            title: t('账号', 'Account'),
            width: 156,
            render: (_, r) => account(r),
          },
          {
            title: t('用户 ID', 'User ID'),
            width: 164,
            render: (_, r) => id(r),
          },
          { title: t('角色', 'Role'), width: 125, render: (_, r) => role(r) },
          {
            title: t('部门', 'Department'),
            width: 105,
            render: (_, r) => r.unitName || r.unit || '—',
          },
          {
            title: t('登录状态', 'Status'),
            width: 94,
            render: (_, r) => state(r),
          },
          {
            title: t('注册时间', 'Created'),
            width: 146,
            render: (_, r) => date(r.createdAt, lang),
          },
          ...(showActions
            ? [
                {
                  title: t('操作', 'Actions'),
                  width: users?.actions ? 268 : 116,
                  render: (_: unknown, r: User) => actions(r) || '—',
                },
              ]
            : []),
        ]}
        compact={(row) => (
          <>
            <div className="yk-split">
              <div>{account(row)}</div>
              {state(row)}
            </div>
            <div className="yk-split">
              {id(row)}
              <span>
                {role(row)}
                {row.unit ? ' · ' + (row.unitName || row.unit) : ''}
              </span>
            </div>
            <div className="yk-muted">{date(row.createdAt, lang)}</div>
            {actions(row)}
          </>
        )}
      />
      {item !== undefined && (
        <AccountEditor
          c={c}
          item={item}
          close={() => edit(undefined)}
          refresh={list.reload}
        />
      )}
    </div>
  );
}
function RoleEditor({
  c,
  item,
  close,
  saved,
  perms,
}: {
  c: Common;
  item: Role | null;
  close(): void;
  saved(): void;
  perms: { key: string; name: string; global: boolean }[];
}) {
  const { client, lang } = c;
  const t = tr(lang);
  const [form] = Form.useForm();
  const scope = Form.useWatch('scope', form) ?? item?.scope ?? 'self';
  const { busy, run } = useAction(lang);
  const submit = (v: Role) =>
    run(
      async () => {
        await client.changeRole(v.key, {
          revision: item?.revision || 0,
          name: v.name.trim(),
          scope: v.scope,
          permissions: v.permissions || [],
        });
        saved();
        close();
      },
      t('角色已保存', 'Role saved'),
    );
  const global = perms.filter((p) => p.global).map((p) => p.key);
  return (
    <Modal
      width={624}
      open
      title={item ? t('编辑角色', 'Edit role') : t('新建角色', 'New role')}
      onCancel={close}
      confirmLoading={busy}
      okText={t('保存角色', 'Save role')}
      okButtonProps={{ form: 'yk-role', htmlType: 'submit' }}
    >
      <Form
        form={form}
        id="yk-role"
        disabled={busy}
        layout="vertical"
        initialValues={item ?? { scope: 'self', permissions: [] }}
        onFinish={submit}
      >
        <div className="yk-dialog-grid">
          <Form.Item
            name="name"
            label={t('角色名称', 'Role name')}
            rules={namedRules}
          >
            <Input maxLength={64} />
          </Form.Item>
          <Form.Item
            name="key"
            label={t('角色标识', 'Role key')}
            rules={keyRules(lang)}
          >
            <Input maxLength={63} disabled={!!item} />
          </Form.Item>
        </div>
        <Form.Item
          name="scope"
          label={t('数据范围', 'Data scope')}
          rules={[{ required: true }]}
        >
          <Select
            options={scopeOptions(lang)}
            onChange={(value) => {
              if (value !== 'all')
                form.setFieldValue(
                  'permissions',
                  (form.getFieldValue('permissions') || []).filter(
                    (p: string) => !global.includes(p),
                  ),
                );
            }}
          />
        </Form.Item>
        <Form.Item
          name="permissions"
          label={t('功能权限', 'Permissions')}
          extra={
            scope !== 'all'
              ? t(
                  '全局权限需选择全部数据。',
                  'Global permissions require access to all data.',
                )
              : null
          }
        >
          <Checkbox.Group className="yk-permissions">
            {perms.map((p) => (
              <Checkbox
                key={p.key}
                value={p.key}
                disabled={p.global && scope !== 'all'}
              >
                {lang === 'en-US' ? p.key : p.name}
              </Checkbox>
            ))}
          </Checkbox.Group>
        </Form.Item>
        {item && (
          <div className="yk-change">
            {t(
              '保存后，该角色下的用户需重新登录。',
              'Users assigned to this role will need to sign in again.',
            )}
          </div>
        )}
      </Form>
    </Modal>
  );
}
function scopeOptions(lang: Common['lang']) {
  const t = tr(lang);
  return [
    { value: 'self', label: t('仅本人', 'Self') },
    { value: 'unit', label: t('本部门', 'Department') },
    { value: 'tree', label: t('本部门及下级', 'Department and descendants') },
    { value: 'all', label: t('全部数据', 'All data') },
  ];
}
export function Roles(c: Common) {
  const { client, lang } = c;
  const t = tr(lang);
  const [item, edit] = useState<Role | null>();
  const [page, setPage] = useState(1);
  const { busy, run } = useAction(lang);
  const list = useLoad(
    () =>
      Promise.all([
        client.roles({ offset: (page - 1) * pageSize, limit: pageSize }),
        client.permissions(),
      ]),
    String(page),
    lang,
  );
  const info = list.data?.[1];
  const names = useMemo(
    () =>
      new Map(
        info?.items.map((p) => [p.key, lang === 'en-US' ? p.key : p.name]),
      ),
    [info, lang],
  );
  const scope = (row: Role) =>
    scopeOptions(lang).find((v) => v.value === row.scope)?.label ?? row.scope;
  const rights = (row: Role) =>
    row.permissions?.length ? (
      <details>
        <summary>
          {t(
            row.permissions.length + ' 项权限',
            row.permissions.length + ' permissions',
          )}
        </summary>
        {row.permissions.map((p) => (
          <div key={p} className="yk-muted">
            {names.get(p) ?? p}
          </div>
        ))}
      </details>
    ) : (
      '—'
    );
  const title = (row: Role) => (
    <>
      {roleLabel(c, row.key, row.name)}
      <div className="yk-muted">{row.key}</div>
    </>
  );
  const actions = (row: Role) =>
    info?.builtins.includes(row.key) ? (
      <Tag>{t('内置', 'Built-in')}</Tag>
    ) : (
      <div className="yk-actions">
        <Button type="link" onClick={() => edit(row)}>
          {t('编辑', 'Edit')}
        </Button>
        <Popconfirm
          title={t('删除此角色？', 'Delete this role?')}
          onConfirm={() =>
            run(async () => {
              await client.deleteRole(row.key, { revision: row.revision });
              if (list.data?.[0].items.length === 1 && page > 1)
                setPage(page - 1);
              else list.reload();
            })
          }
        >
          <Button danger type="link" disabled={busy}>
            {t('删除', 'Delete')}
          </Button>
        </Popconfirm>
      </div>
    );
  return (
    <div className="yk-panel">
      <div className="yk-toolbar">
        <Button icon={<ReloadOutlined />} onClick={list.reload}>
          {t('刷新', 'Refresh')}
        </Button>
        <Button
          className="yk-end"
          type="primary"
          icon={<PlusOutlined />}
          disabled={!info}
          onClick={() => edit(null)}
        >
          {t('新建角色', 'New role')}
        </Button>
      </div>
      <LoadError lang={lang} request={list} />
      <Rows<Role>
        lang={lang}
        rowKey={(v) => v.key}
        page={page}
        total={list.data?.[0].total}
        onChange={setPage}
        rows={list.data?.[0].items}
        loading={list.loading}
        columns={[
          { title: t('角色', 'Role'), render: (_, r) => title(r) },
          { title: t('数据范围', 'Scope'), render: (_, r) => scope(r) },
          { title: t('功能权限', 'Permissions'), render: (_, r) => rights(r) },
          { title: t('操作', 'Actions'), render: (_, r) => actions(r) },
        ]}
        compact={(r) => (
          <>
            <div className="yk-split">
              <span>{title(r)}</span>
              {actions(r)}
            </div>
            <div>{scope(r)}</div>
            {rights(r)}
          </>
        )}
      />
      {item !== undefined && info && (
        <RoleEditor
          c={c}
          perms={info.items}
          item={item}
          close={() => edit(undefined)}
          saved={list.reload}
        />
      )}
    </div>
  );
}
export function Audit(c: Common) {
  const { client, lang } = c;
  const t = tr(lang);
  const [page, setPage] = useState(1);
  const [filters, setFilters] = useState<{
    actorId?: string;
    requestId?: string;
    createdFrom?: number;
    createdTo?: number;
  }>({});
  const query = useLoad(
    () =>
      client.audit({
        ...filters,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    JSON.stringify([page, filters]),
    lang,
  );
  const time = (row: Event) => date(row.createdAt, lang);
  const name = (row: Event) => (
    <span title={row.action}>
      {c.auditNames && Object.hasOwn(c.auditNames, row.action)
        ? c.auditNames[row.action]
        : row.action}
    </span>
  );
  const user = (id: string) => <Identifier value={id} lang={lang} />;
  const [form] = Form.useForm();
  const status = (row: Event) => (
    <Tag color={row.result === 'success' ? 'success' : 'default'}>
      {row.result === 'success' ? t('已记录', 'Recorded') : row.result}
    </Tag>
  );
  return (
    <div className="yk-panel">
      <Form
        form={form}
        layout="inline"
        className="yk-toolbar"
        onFinish={(values) => {
          const range = values.when;
          setFilters({
            actorId: values.actor?.trim() || undefined,
            requestId: values.request?.trim() || undefined,
            createdFrom: range?.[0]?.startOf('day').unix(),
            createdTo: range?.[1]?.add(1, 'day').startOf('day').unix(),
          });
          setPage(1);
        }}
      >
        <Form.Item name="actor">
          <Input
            allowClear
            placeholder={t('操作人 ID', 'Actor ID')}
            maxLength={64}
          />
        </Form.Item>
        <Form.Item name="request">
          <Input
            allowClear
            placeholder={t('请求编号', 'Request ID')}
            maxLength={64}
          />
        </Form.Item>
        <Form.Item name="when">
          <DatePicker.RangePicker />
        </Form.Item>
        <Button htmlType="submit" type="primary">
          {t('查询', 'Search')}
        </Button>
        <Button
          onClick={() => {
            form.resetFields();
            setFilters({});
            setPage(1);
          }}
        >
          {t('重置', 'Reset')}
        </Button>
      </Form>
      <LoadError request={query} lang={lang} />
      <Rows<Event>
        lang={lang}
        rowKey={(v) => v.id}
        width={936}
        page={page}
        total={query.data?.total}
        onChange={setPage}
        rows={query.data?.items}
        loading={query.loading}
        columns={[
          { title: t('操作时间', 'Time'), render: (_, r) => time(r) },
          {
            title: t('操作人 ID', 'Actor ID'),
            render: (_, r) => user(r.actorId),
          },
          { title: t('操作', 'Action'), render: (_, r) => name(r) },
          {
            title: t('操作对象', 'Resource'),
            render: (_, r) => user(r.target),
          },
          {
            title: t('结果', 'Result'),
            width: 90,
            render: (_, r) => status(r),
          },
          {
            title: t('请求编号', 'Request ID'),
            render: (_, r) => user(r.requestId),
          },
        ]}
        compact={(r) => (
          <>
            <div className="yk-split">
              {name(r)}
              {status(r)}
            </div>
            <div className="yk-muted">{time(r)}</div>
            <div className="yk-split">
              {t('操作人', 'Actor')}
              {user(r.actorId)}
            </div>
            <div className="yk-split">
              {t('操作对象', 'Resource')}
              {user(r.target)}
            </div>
            <div className="yk-split">
              {t('请求编号', 'Request ID')}
              {user(r.requestId)}
            </div>
          </>
        )}
      />
    </div>
  );
}
