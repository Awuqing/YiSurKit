import { Button, Form, Modal, Select, Switch } from 'antd';
import type { Menu, Preferences } from '../../../sdk/typescript/src';
import { tr, useAction } from '../system/shared';
import type { FeatureProps } from './shared';

export default function Personalize({
  client,
  lang,
  prefs,
  pages,
  close,
}: Pick<FeatureProps, 'client' | 'lang'> & {
  prefs: Preferences;
  pages: Menu[];
  close: () => void;
}) {
  const { run, busy } = useAction(lang);
  const t = tr(lang);
  const zones = [
    ...new Set([
      'UTC',
      Intl.DateTimeFormat().resolvedOptions().timeZone,
      'Asia/Shanghai',
      ...Intl.supportedValuesOf('timeZone'),
    ]),
  ];
  const options = (v: Array<string | number>) =>
    v.map((value) => ({ label: String(value), value }));
  const homeOptions = pages.map((v) => ({
    value: v.key,
    label: (lang === 'en-US' && v.titleEn) || v.title,
  }));
  const hidden = [
    ['users.id', '用户编号', 'User ID'],
    ['users.unit', '用户部门', 'User department'],
    ['users.role', '用户角色', 'User role'],
    ['users.state', '登录状态', 'Login status'],
    ['users.created', '注册时间', 'Registration date'],
    ['roles.scope', '角色数据范围', 'Role scope'],
    ['roles.permissions', '角色权限', 'Role permissions'],
    ['directory.access', '菜单权限', 'Menu permission'],
    ['directory.position', '菜单和部门排序', 'Menu and department order'],
    ['directory.state', '菜单和部门状态', 'Menu and department state'],
    ['audit.actor', '日志操作人', 'Log actor'],
    ['audit.object', '日志对象', 'Log object'],
    ['audit.result', '日志结果', 'Log outcome'],
  ].map(([value, zh, en]) => ({ value, label: t(zh, en) }));
  return (
    <Modal
      open
      title={t('界面偏好', 'Display preferences')}
      onCancel={close}
      footer={null}
    >
      <Form<Preferences>
        initialValues={{
          ...prefs,
          numberFormat: prefs.numberFormat || 'locale',
          layout: prefs.layout || 'side',
          homepage: homeOptions.some((v) => v.value === prefs.homepage)
            ? prefs.homepage
            : '',
          hiddenColumns: prefs.hiddenColumns ?? [],
        }}
        layout="vertical"
        onFinish={(v) =>
          void run(async () => {
            await client.savePreferences({ ...prefs, ...v });
            if (v.language) localStorage.setItem('kit.language', v.language);
            else localStorage.removeItem('kit.language');
            window.dispatchEvent(new Event('kit:settings'));
            close();
          }, t('偏好已保存', 'Preferences saved'))
        }
      >
        <div className="yk-fields">
          <Form.Item name="language" label={t('语言', 'Language')}>
            <Select
              options={[
                { value: '', label: t('跟随站点', 'Site default') },
                { value: 'zh-CN', label: '简体中文' },
                { value: 'en-US', label: 'English' },
              ]}
            />
          </Form.Item>
          <Form.Item name="mode" label={t('主题', 'Theme')}>
            <Select
              options={[
                { value: 'light', label: t('浅色', 'Light') },
                { value: 'dark', label: t('深色', 'Dark') },
                { value: 'auto', label: t('跟随系统', 'System') },
              ]}
            />
          </Form.Item>
          <Form.Item name="timezone" label={t('时区', 'Time zone')}>
            <Select
              showSearch={{ optionFilterProp: 'label' }}
              options={[
                { value: '', label: t('本机时区', 'Device') },
                ...options(zones),
              ]}
            />
          </Form.Item>
          <Form.Item name="dateFormat" label={t('日期格式', 'Date format')}>
            <Select
              options={[
                { value: 'locale', label: t('按语言显示', 'Localized') },
                { value: 'iso', label: 'YYYY-MM-DD' },
              ]}
            />
          </Form.Item>
          <Form.Item name="numberFormat" label={t('数字格式', 'Number format')}>
            <Select
              options={[
                { value: 'locale', label: t('按语言显示', 'Localized') },
                ...['en-US', 'de-DE', 'fr-FR'].map((value) => ({
                  value,
                  label: new Intl.NumberFormat(value).format(1234.56),
                })),
              ]}
            />
          </Form.Item>
          <Form.Item name="homepage" label={t('登录首页', 'Home page')}>
            <Select
              options={[
                { value: '', label: t('首个可用页面', 'First available page') },
                ...homeOptions,
              ]}
              showSearch={{ optionFilterProp: 'label' }}
            />
          </Form.Item>
          <Form.Item name="currency" label={t('默认货币', 'Default currency')}>
            <Select
              options={options(['CNY', 'USD', 'EUR', 'GBP', 'JPY', 'HKD'])}
            />
          </Form.Item>
          <Form.Item name="pageSize" label={t('每页条数', 'Rows per page')}>
            <Select options={options([10, 20, 50, 100])} />
          </Form.Item>
          <Form.Item name="layout" label={t('内容宽度', 'Content width')}>
            <Select
              options={[
                { value: 'side', label: t('自适应', 'Fluid') },
                { value: 'wide', label: t('居中阅读', 'Centered') },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="tabs"
            valuePropName="checked"
            label={t('保留标签页', 'Keep page tabs')}
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="dense"
            valuePropName="checked"
            label={t('紧凑显示', 'Compact view')}
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="collapsed"
            valuePropName="checked"
            label={t('收起侧栏', 'Collapse sidebar')}
          >
            <Switch />
          </Form.Item>
        </div>
        <Form.Item name="hiddenColumns" label={t('隐藏列表列', 'Hide columns')}>
          <Select
            mode="multiple"
            allowClear
            showSearch={{ optionFilterProp: 'label' }}
            maxTagCount="responsive"
            placeholder={t('默认显示全部', 'Show all by default')}
            options={hidden}
          />
        </Form.Item>
        <Button htmlType="submit" type="primary" loading={busy}>
          {t('保存', 'Save')}
        </Button>
      </Form>
    </Modal>
  );
}
