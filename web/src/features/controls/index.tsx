import ConfigStatus from './Status';
import { useState, type ReactNode } from 'react';
import {
  App,
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { tr, LoadError, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';
import type {
  Brand,
  SiteControls,
  Rollout,
  Translation,
  NavigationRule,
} from '../../../../sdk/typescript/src';
import { People } from '../People';
import { contents } from '../../resources/fileData';
import { timestamp, localTime } from '../localTime';
import { History } from './Versions';

type Named = { key: string };
type ListProps<T> = {
  lang: FeatureProps['lang'];
  items: T[];
  blank: T;
  title: string;
  fields: (v: T) => ReactNode;
  description: (v: T) => ReactNode;
  save: (items: T[]) => Promise<void>;
  busy: boolean;
};
function Rules<T extends Named>({
  lang,
  items,
  blank,
  title,
  fields,
  description,
  save,
  busy,
}: ListProps<T>) {
  const t = tr(lang),
    [selected, edit] = useState<T>();
  return (
    <>
      <div className="yk-toolbar">
        <Button type="primary" onClick={() => edit(blank)}>
          {title}
        </Button>
      </div>
      <Table<T>
        size="middle"
        rowKey="key"
        dataSource={items}
        scroll={{ x: 490 }}
        pagination={false}
        columns={[
          {
            title: t('标识', 'Key'),
            width: 148,
            dataIndex: 'key',
            ellipsis: true,
          },
          { title: t('设置', 'Settings'), render: (_, v) => description(v) },
          {
            title: t('操作', 'Actions'),
            width: 148,
            render: (_, v) => (
              <Space size={0}>
                <Button type="link" onClick={() => edit(v)}>
                  {t('编辑', 'Edit')}
                </Button>
                <Popconfirm
                  title={t('移除此项？', 'Remove this entry?')}
                  onConfirm={() => save(items.filter((k) => k.key !== v.key))}
                >
                  <Button type="link" danger>
                    {t('移除', 'Remove')}
                  </Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
      {selected && (
        <Modal
          open
          title={selected.key || title}
          footer={null}
          onCancel={() => edit(undefined)}
        >
          <Form
            layout="vertical"
            initialValues={selected}
            onFinish={async (v) => {
              const next = { ...selected, ...v };
              await save(
                selected.key
                  ? items.map((x) => (x.key === selected.key ? next : x))
                  : [...items, next]
              );
            }}
          >
            {fields(selected)}
            <Button type="primary" htmlType="submit" loading={busy}>
              {t('保存', 'Save')}
            </Button>
          </Form>
        </Modal>
      )}
    </>
  );
}
function Logo({
  value,
  onChange,
  lang,
  id,
}: {
  value?: string;
  onChange?: (url: string) => void;
  lang: FeatureProps['lang'];
  id?: string;
}) {
  const t = tr(lang),
    { message } = App.useApp();
  return (
    <Space wrap>
      {value && (
        <>
          <img
            src={value}
            alt={t('网站图标', 'Site icon')}
            width="32"
            height="32"
          />
          <Button onClick={() => onChange?.('')}>{t('移除', 'Remove')}</Button>
        </>
      )}
      <input
        type="file"
        id={id}
        accept="image/png"
        style={{ maxWidth: '100%' }}
        onChange={async (e) => {
          const f = e.target.files?.[0];
          e.target.value = '';
          if (!f) return;
          try {
            if (f.type !== 'image/png' || f.size > 29000) throw new Error();
            const url = 'data:image/png;base64,' + (await contents(f));
            const img = new Image();
            img.src = url;
            await img.decode();
            if (img.width > 512 || img.height > 512) throw new Error();
            onChange?.(url);
          } catch {
            message.error(
              t(
                '请使用不超过 28 KB、512 像素的 PNG 图标',
                'Use a PNG up to 28 KB and 512 pixels'
              )
            );
          }
        }}
      />
    </Space>
  );
}
export default function Settings(props: FeatureProps) {
  const { client, lang, session } = props,
    t = tr(lang);
  const [tab, select] = useState('brand');
  const q = useLoad(
    async () => {
      const [site, roles, endpoints] = await Promise.all([
        client.siteControls(),
        client.roles({ limit: 200 }),
        session.menus.some((m) => m.component === 'gateway')
          ? client.endpoints()
          : undefined,
      ]);
      return {
        site,
        roles: roles.items,
        endpoints: endpoints?.items.filter((e) => !e.protected) || [],
      };
    },
    'site',
    lang
  );
  const site = q.data?.site;
  const { run, busy } = useAction(lang);
  const refresh = () => {
    q.reload();
    window.dispatchEvent(new Event('kit:settings'));
  };
  const save = (patch: Partial<SiteControls>) =>
    run(async () => {
      if (!site) return;
      await client.saveSiteControls({ ...site, ...patch });
      refresh();
    }, t('设置已保存', 'Settings saved'));
  const options = session.menus
    .filter(
      (m) => m.component && !['controls', 'menus', 'roles'].includes(m.key)
    )
    .map((m) => ({ label: m.title, value: m.key }));
  const tkey = (v: Named) => (
    <Form.Item
      label={t('标识', 'Key')}
      name="key"
      rules={[
        {
          required: true,
          pattern: /^[a-z][a-z0-9_-]{0,62}$/,
          message: t(
            '请用小写字母开头，可含数字、短横线和下划线',
            'Start with a lowercase letter. Digits, dashes and underscores are allowed.'
          ),
        },
      ]}
    >
      <Input disabled={!!v.key} maxLength={63} />
    </Form.Item>
  );
  const panel = { lang, busy };
  return (
    <section className="yk-panel">
      <Tabs
        activeKey={tab}
        onChange={select}
        items={[
          { key: 'brand', label: t('网站信息', 'Brand') },
          { key: 'maintenance', label: t('维护公告', 'Maintenance') },
          { key: 'flags', label: t('功能开关', 'Features') },
          { key: 'links', label: t('菜单显示', 'Menu display') },
          { key: 'words', label: t('多语言', 'Translations') },
          { key: 'history', label: t('变更历史', 'History') },
          { key: 'status', label: t('生效状态', 'Sync status') },
        ]}
      />
      <LoadError request={q} lang={lang} />
      {q.loading && <Spin />}
      {tab === 'status' && <ConfigStatus lang={lang} client={client} />}
      {site && tab === 'brand' && (
        <Form<Brand>
          layout="vertical"
          initialValues={site.brand}
          style={{ maxWidth: 680 }}
          onFinish={(brand) => save({ brand })}
        >
          <div className="yk-fields">
            <Form.Item
              name="name"
              label={t('系统名称', 'Site name')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={40} />
            </Form.Item>
            <Form.Item
              name="language"
              label={t('默认语言', 'Default language')}
            >
              <Select
                options={[
                  { label: '简体中文', value: 'zh-CN' },
                  { label: 'English', value: 'en-US' },
                ]}
              />
            </Form.Item>
            <Form.Item name="logo" label={t('品牌标志', 'Logo')}>
              <Logo lang={lang} />
            </Form.Item>
            <Form.Item name="favicon" label={t('网站图标', 'Site icon')}>
              <Logo lang={lang} />
            </Form.Item>
            <Form.Item name="primary" label={t('主题色', 'Theme color')}>
              <Select
                options={[
                  '#0052d9',
                  '#006b59',
                  '#6532a8',
                  '#a12835',
                  '#904800',
                ].map((value, i) => ({
                  value,
                  label: (
                    <Space>
                      <span
                        style={{
                          display: 'inline-block',
                          height: 12,
                          width: 12,
                          backgroundColor: value,
                        }}
                      />
                      {
                        [
                          t('蓝色', 'Blue'),
                          t('青色', 'Teal'),
                          t('紫色', 'Purple'),
                          t('红色', 'Red'),
                          t('橙色', 'Orange'),
                        ][i]
                      }
                    </Space>
                  ),
                }))}
              />
            </Form.Item>
          </div>
          <Form.Item name="greeting" label={t('登录页说明', 'Sign-in message')}>
            <Input maxLength={128} />
          </Form.Item>
          <Form.Item name="copyright" label={t('版权信息', 'Copyright')}>
            <Input maxLength={120} />
          </Form.Item>
          <Button type="primary" loading={busy} htmlType="submit">
            {t('保存', 'Save')}
          </Button>
        </Form>
      )}
      {site && tab === 'maintenance' && (
        <Form
          layout="vertical"
          style={{ maxWidth: 680 }}
          initialValues={{
            ...site.maintenance,
            start: localTime(site.maintenance.start),
            end: localTime(site.maintenance.end),
          }}
          onFinish={(v) =>
            void save({
              maintenance: {
                ...v,
                users: v.users || [],
                start: timestamp(v.start),
                end: timestamp(v.end),
              },
            })
          }
        >
          <Alert
            showIcon
            type="info"
            title={t(
              '维护期间仅初始管理员和放行账号可使用后台。',
              'Only the initial administrator and exempt users retain access.'
            )}
          />
          <Form.Item
            label={t('维护模式', 'Maintenance mode')}
            name="enabled"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item label={t('维护公告', 'Notice')} name="message">
            <Input maxLength={220} />
          </Form.Item>
          <div className="yk-fields">
            <Form.Item
              label={t('开始时间，留空立即开始', 'Start, blank for now')}
              name="start"
            >
              <Input type="datetime-local" />
            </Form.Item>
            <Form.Item
              label={t(
                '结束时间，留空手动结束',
                'End, blank for manual control'
              )}
              name="end"
            >
              <Input type="datetime-local" />
            </Form.Item>
          </div>
          <Form.Item name="users" label={t('放行账号', 'Exempt users')}>
            <People multiple lang={lang} client={client} />
          </Form.Item>
          <Button htmlType="submit" loading={busy} type="primary">
            {t('保存', 'Save')}
          </Button>
        </Form>
      )}
      {site && tab === 'flags' && (
        <Rules<Rollout>
          {...panel}
          title={t('添加开关', 'New feature')}
          items={site.flags}
          save={(flags) => save({ flags })}
          blank={{
            key: '',
            enabled: true,
            percent: 100,
            roles: [],
            users: [],
            operation: '',
          }}
          description={(v) => (
            <Space wrap>
              <Tag color={v.enabled ? 'green' : undefined}>
                {v.enabled ? v.percent + '%' : t('关闭', 'Off')}
              </Tag>
              {v.operation || t('业务功能', 'Application feature')}
            </Space>
          )}
          fields={(v) => (
            <>
              {tkey(v)}
              <Form.Item
                name="operation"
                label={t('关联接口，可选', 'Endpoint, optional')}
              >
                <Select
                  showSearch={{ optionFilterProp: 'label' }}
                  allowClear
                  options={q.data?.endpoints.map((e) => ({
                    value: e.name,
                    label: e.summary + ' · ' + e.name,
                  }))}
                />
              </Form.Item>
              <div className="yk-fields">
                <Form.Item
                  name="enabled"
                  label={t('开启', 'Enabled')}
                  valuePropName="checked"
                >
                  <Switch />
                </Form.Item>
                <Form.Item
                  name="percent"
                  label={t('开放比例（%）', 'Rollout (%)')}
                  rules={[{ required: true }]}
                >
                  <InputNumber min={0} max={100} precision={0} />
                </Form.Item>
              </div>
              <Form.Item name="roles" label={t('主角色', 'Primary role')}>
                <Select
                  mode="multiple"
                  allowClear
                  options={q.data?.roles.map((r) => ({
                    value: r.key,
                    label: r.name,
                  }))}
                />
              </Form.Item>
              <Form.Item
                name="users"
                label={t('指定账号', 'Users')}
                extra={t(
                  '角色和账号都留空时，面向全部有权限的用户。',
                  'Leave both empty to include all authorized users.'
                )}
              >
                <People multiple client={client} lang={lang} />
              </Form.Item>
            </>
          )}
        />
      )}
      {site && tab === 'links' && (
        <Rules<NavigationRule>
          {...panel}
          title={t('添加规则', 'Add rule')}
          items={site.rules}
          save={(rules) => save({ rules })}
          blank={{
            key: '',
            hidden: false,
            retain: false,
            external: '',
            params: '',
          }}
          description={(v) => (
            <Space wrap>
              {options.find((m) => m.value === v.key)?.label}
              {v.hidden && <Tag>{t('隐藏', 'Hidden')}</Tag>}
              {v.retain && <Tag>{t('保留状态', 'Keep state')}</Tag>}
              {v.external && <Tag>{t('外部链接', 'External')}</Tag>}
            </Space>
          )}
          fields={(v) => (
            <>
              <Form.Item
                label={t('菜单', 'Menu')}
                name="key"
                rules={[{ required: true }]}
              >
                <Select
                  disabled={!!v.key}
                  showSearch={{ optionFilterProp: 'label' }}
                  options={options}
                />
              </Form.Item>
              <Form.Item noStyle shouldUpdate>
                {({ getFieldValue }) => {
                  const item = session.menus.find(
                    (m) => m.key === getFieldValue('key')
                  );
                  const keep =
                    item &&
                    ([
                      'articles',
                      'tickets',
                      'dictionary',
                      'settings',
                      'jobs',
                      'traces',
                      'designer',
                      'workflow',
                    ].includes(item.component) ||
                      /^(generated|plugin)\./.test(item.component));
                  return (
                    <>
                      <div className="yk-fields">
                        <Form.Item
                          label={t('导航中隐藏', 'Hide in navigation')}
                          name="hidden"
                          valuePropName="checked"
                        >
                          <Switch />
                        </Form.Item>
                        {keep && (
                          <Form.Item
                            label={t('切换后保留状态', 'Keep view state')}
                            name="retain"
                            valuePropName="checked"
                          >
                            <Switch disabled={!!getFieldValue('external')} />
                          </Form.Item>
                        )}
                      </div>
                      {item?.path.startsWith('/pages/') && (
                        <Form.Item
                          label={t('外部链接，可选', 'External HTTPS link')}
                          name="external"
                        >
                          <Input placeholder="https://" maxLength={512} />
                        </Form.Item>
                      )}
                      {!getFieldValue('external') && (
                        <Form.Item
                          label={t('页面参数，可选', 'Route parameters')}
                          name="params"
                        >
                          <Input placeholder="view=active" maxLength={512} />
                        </Form.Item>
                      )}
                    </>
                  );
                }}
              </Form.Item>
            </>
          )}
        />
      )}
      {site && tab === 'words' && (
        <Rules<Translation>
          {...panel}
          title={t('添加词条', 'Add translation')}
          items={site.words}
          save={(words) => save({ words })}
          blank={{ key: '', chinese: '', english: '' }}
          description={(v) => v.chinese + ' · ' + v.english}
          fields={(v) => (
            <>
              {tkey(v)}
              <Form.Item
                label="简体中文"
                name="chinese"
                rules={[{ required: true, whitespace: true }]}
              >
                <Input maxLength={128} />
              </Form.Item>
              <Form.Item
                label="English"
                name="english"
                rules={[{ required: true, whitespace: true }]}
              >
                <Input maxLength={128} />
              </Form.Item>
            </>
          )}
        />
      )}
      {site && tab === 'history' && (
        <History client={client} lang={lang} refresh={refresh} />
      )}
    </section>
  );
}
