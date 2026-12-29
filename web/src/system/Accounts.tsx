import {
  Button,
  Checkbox,
  DatePicker,
  Descriptions,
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
  entryKey,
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
import { actionName, permissionName } from './labels';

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
  const [form] = Form.useForm();
  const enabled = Form.useWatch('enabled', form) ?? !item?.disabled;
  const departments = refs.data?.[1].items ?? [];
  const unitNames = new Map(departments.map((u) => [u.key, u]));
  const unitPath = (key: string): string => {
    const names: string[] = [];
    for (let unit = unitNames.get(key); unit; unit = unitNames.get(unit.parent))
      names.unshift(unit.name);
    return names.join(' / ');
  };
  const ok = async (v: {
    name: string;
    phone: string;
    email?: string;
    role: string;
    unit?: string;
    enabled: boolean;
  }) => {
    await run(async () => {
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
          contact: { name: v.name.trim(), email: v.email?.trim() || '' },
          role: v.role,
          unit: v.unit || '',
          disabled: !v.enabled,
        });
      else if (c.users?.toggleLogin) await c.users.toggleLogin(item, v.enabled);
      else return;
      close();
      refresh();
    }, t('账号已保存', 'Account saved'));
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
        item ? t('保存修改', 'Save changes') : t('新建用户', 'Create user')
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
        form={form}
        layout="vertical"
        initialValues={{
          name: item?.name,
          email: item?.email,
          role: item?.role || 'user',
          unit: item?.unit || undefined,
          enabled: !item?.disabled,
        }}
        disabled={busy}
        onValuesChange={() => setOperation(newKey())}
        onFinish={ok}
      >
        {(!item || owner) && (
          <>
            <Form.Item
              name="name"
              label={t('用户名称', 'Display name')}
              rules={namedRules}
            >
              <Input maxLength={64} />
            </Form.Item>
            {!item && (
              <Form.Item
                name="phone"
                label={t('手机号', 'Phone number')}
                rules={[
                  {
                    required: true,
                    pattern: /^1[3-9]\d{9}$/,
                    message: t(
                      '请输入有效手机号',
                      'Enter a valid mobile number',
                    ),
                  },
                ]}
              >
                <Input inputMode="tel" autoComplete="off" maxLength={11} />
              </Form.Item>
            )}
            <Form.Item
              name="email"
              label={t('邮箱', 'Email')}
              rules={[{ type: 'email' }]}
            >
              <Input type="email" maxLength={254} />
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
                options={departments
                  .filter((u) => u.enabled)
                  .map((u) => ({
                    value: u.key,
                    label: unitPath(u.key),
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
        {item && (
          <p className="yk-change" role="status">
            {!enabled
              ? t(
                  '停用后，该用户会立即退出，无法再登录。',
                  'Disabling access signs this user out and prevents new sign-ins.',
                )
              : item.disabled
              ? t(
                  '保存后，该用户可以重新登录。',
                  'This user will be able to sign in again.',
                )
              : t(
                  '保存后，该用户需重新登录。',
                  'This user will need to sign in again.',
                )}
          </p>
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
  const [closing, closeAccount] = useState<User>();
  const { busy: closingNow, run: confirmClose } = useAction(lang);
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
    row.owner ? t('主管理员', 'Owner') : roleLabel(c, row.role, row.roleName);
  const state = (row: User) => (
    <Tag color={row.disabled ? 'default' : 'success'}>
      {row.closedAt
        ? t('已注销', 'Closed')
        : row.disabled
        ? t('已停用', 'Disabled')
        : t('正常', 'Active')}
    </Tag>
  );
  const actions = (row: User) => {
    const allowed =
      !row.closedAt &&
      !row.owner &&
      row.id !== c.userId &&
      (can('owner') || (!!users?.toggleLogin && row.role === 'user'));
    const custom = users?.actions?.(row);
    return allowed || custom ? (
      <div className="yk-actions">
        {custom}
        {allowed && (
          <>
            <Button type="link" onClick={() => edit(row)}>
              {t('编辑权限', 'Edit access')}
            </Button>
            {row.canClose && can('owner') && (
              <Button type="link" danger onClick={() => closeAccount(row)}>
                {t('注销账号', 'Close account')}
              </Button>
            )}
          </>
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
          placeholder={t('姓名、账号或用户编号', 'Name, account or user ID')}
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
            key: 'users.id',
            title: t('用户编号', 'User ID'),
            width: 164,
            render: (_, r) => id(r),
          },
          {
            key: 'users.role',
            title: t('角色', 'Role'),
            width: 125,
            render: (_, r) => role(r),
          },
          {
            key: 'users.unit',
            title: t('部门', 'Department'),
            width: 105,
            render: (_, r) => r.unitName || r.unit || '—',
          },
          {
            key: 'users.state',
            title: t('登录状态', 'Status'),
            width: 94,
            render: (_, r) => state(r),
          },
          {
            key: 'users.created',
            title: t('注册时间', 'Created'),
            width: 146,
            render: (_, r) => date(r.createdAt, lang),
          },
          ...(showActions
            ? [
                {
                  title: t('操作', 'Actions'),
                  width: users?.actions
                    ? 268
                    : list.data?.items.some((row) => row.canClose)
                    ? 190
                    : 116,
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
      {closing && (
        <Modal
          open
          destroyOnHidden
          title={t('注销账号', 'Close account')}
          onCancel={() => closeAccount(undefined)}
          mask={{ closable: !closingNow }}
          okButtonProps={{
            danger: true,
            form: 'yk-close-account',
            htmlType: 'submit',
          }}
          okText={t('确认注销', 'Close account')}
          cancelButtonProps={{ disabled: closingNow }}
          confirmLoading={closingNow}
        >
          <p className="yk-change">
            {closing.name} · {closing.phone}
          </p>
          <p>
            {t(
              '注销后不能重新启用，原账号和手机号会保留。请确认工作已交接。',
              'The account cannot be reactivated. The account and phone number stay reserved. Hand over ongoing work first.',
            )}
          </p>
          <Form
            layout="vertical"
            id="yk-close-account"
            onFinish={(v: { reason: string; otp?: string }) =>
              void confirmClose(async () => {
                await client.closeAccount(closing.id, {
                  revision: closing.revision,
                  confirm: closing.id,
                  reason: v.reason.trim(),
                  otp: v.otp,
                });
                closeAccount(undefined);
                list.reload();
              }, t('账号已注销', 'Account closed'))
            }
          >
            <Form.Item
              label={t('注销原因', 'Reason')}
              name="reason"
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={220} />
            </Form.Item>
            {list.data?.closeOtp && (
              <Form.Item
                label={t('管理员动态验证码', 'Your authenticator code')}
                name="otp"
                rules={[{ required: true, pattern: /^\d{6}$/ }]}
              >
                <Input
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                />
              </Form.Item>
            )}
          </Form>
        </Modal>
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
  const [key] = useState(() => item?.key || entryKey('role'));
  const [advanced, expand] = useState(false);
  const scope = Form.useWatch('scope', form) ?? item?.scope ?? 'self';
  const { busy, run } = useAction(lang);
  const submit = (v: Role) =>
    run(async () => {
      await client.changeRole(v.key || key, {
        revision: item?.revision || 0,
        name: v.name.trim(),
        scope: v.scope,
        permissions: v.permissions || [],
      });
      saved();
      close();
    }, t('角色已保存', 'Role saved'));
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
        onFinishFailed={({ errorFields }) => {
          if (errorFields.some((f) => f.name[0] === 'key')) expand(true);
        }}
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
        </div>
        <Form.Item
          name="permissions"
          label={t('功能权限', 'Permissions')}
          extra={
            scope !== 'all' && global.length
              ? t(
                  '其他权限仅适用于「全部数据」。',
                  'To enable the other options, select “All data”.',
                )
              : null
          }
        >
          <Checkbox.Group className="yk-permissions">
            {perms
              .filter((p) => !p.global || scope === 'all')
              .map((p) => (
                <Checkbox key={p.key} value={p.key}>
                  {permissionName(c, p.key, p.name)}
                </Checkbox>
              ))}
          </Checkbox.Group>
        </Form.Item>
        <details
          className="yk-extra"
          open={advanced}
          onToggle={(e) => expand(e.currentTarget.open)}
        >
          <summary>{t('更多设置', 'More options')}</summary>
          <Form.Item
            name="key"
            label={t('角色编号', 'Role ID')}
            rules={keyRules(lang)}
          >
            <Input
              maxLength={63}
              disabled={!!item}
              placeholder={t('留空自动生成', 'Generated if blank')}
            />
          </Form.Item>
        </details>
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
        info?.items.map((p) => [p.key, permissionName(c, p.key, p.name)]),
      ),
    [info, c],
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
            {names.get(p) ?? permissionName(c, p)}
          </div>
        ))}
      </details>
    ) : (
      '—'
    );
  const title = (row: Role) => (
    <span title={row.key}>{roleLabel(c, row.key, row.name)}</span>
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
          title={t(
            '删除角色「' + row.name + '」？',
            'Delete role “' + row.name + '”?',
          )}
          okText={t('删除', 'Delete')}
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
          {
            key: 'roles.scope',
            title: t('数据范围', 'Scope'),
            render: (_, r) => scope(r),
          },
          {
            key: 'roles.permissions',
            title: t('功能权限', 'Permissions'),
            render: (_, r) => rights(r),
          },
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
    actor?: string;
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
    <span title={row.action}>{actionName(c, row.action)}</span>
  );
  const [detail, setDetail] = useState<Event>();
  const actor = (r: Event) =>
    r.actorName ||
    (r.actorId ? (
      <Identifier value={r.actorId} lang={lang} />
    ) : (
      t('系统', 'System')
    ));
  const target = (r: Event) =>
    r.targetName ||
    (r.action === 'sso.login' || r.action === 'sso.revoke' ? (
      t('登录设备', 'Sign-in')
    ) : (
      <Identifier value={r.target} lang={lang} />
    ));
  const showDetails = (r: Event) => (
    <Button type="link" onClick={() => setDetail(r)}>
      {t('查看详情', 'View details')}
    </Button>
  );
  const id = (value: string) => <Identifier full value={value} lang={lang} />;
  const [form] = Form.useForm();
  const status = (row: Event) => (
    <Tag color={row.result === 'success' ? 'success' : 'default'}>
      {row.result === 'success'
        ? t('成功', 'Success')
        : ['failure', 'failed', 'error'].includes(row.result)
        ? t('失败', 'Failed')
        : row.result}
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
            actor: values.actor?.trim() || undefined,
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
            placeholder={
              c.can('users.read')
                ? t('操作人姓名或编号', 'Name or user ID')
                : t('操作人编号', 'User ID')
            }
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
        width={782}
        page={page}
        total={query.data?.total}
        onChange={setPage}
        rows={query.data?.items}
        loading={query.loading}
        columns={[
          { title: t('操作时间', 'Time'), render: (_, r) => time(r) },
          {
            key: 'audit.actor',
            title: t('操作人', 'User'),
            render: (_, r) => actor(r),
          },
          { title: t('操作', 'Action'), render: (_, r) => name(r) },
          {
            key: 'audit.object',
            title: t('操作对象', 'Resource'),
            render: (_, r) => target(r),
          },
          {
            key: 'audit.result',
            title: t('结果', 'Result'),
            width: 90,
            render: (_, r) => status(r),
          },
          {
            title: t('详情', 'Details'),
            width: 118,
            render: (_, r) => showDetails(r),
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
              {actor(r)}
            </div>
            <div className="yk-split">
              {t('操作对象', 'Resource')}
              {target(r)}
            </div>
            <div className="yk-actions">{showDetails(r)}</div>
          </>
        )}
      />
      {detail && (
        <Modal
          open
          title={t('操作详情', 'Activity details')}
          footer={null}
          onCancel={() => setDetail(undefined)}
        >
          <Descriptions
            column={1}
            size="small"
            items={[
              {
                key: 'action',
                label: t('操作', 'Action'),
                children: name(detail),
              },
              { key: 'time', label: t('时间', 'Time'), children: time(detail) },
              {
                key: 'result',
                label: t('结果', 'Result'),
                children: status(detail),
              },
              {
                key: 'actor',
                label: t('操作人编号', 'User ID'),
                children: id(detail.actorId),
              },
              {
                key: 'target',
                label: t('对象编号', 'Resource ID'),
                children: id(detail.target),
              },
              {
                key: 'request',
                label: t('请求编号', 'Request ID'),
                children: id(detail.requestId),
              },
            ]}
          />
        </Modal>
      )}
    </div>
  );
}
