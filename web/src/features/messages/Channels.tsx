import { useState } from 'react';
import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Switch,
  Tag,
} from 'antd';
import type { SMSMapping, NotifyChannel } from '../../../../sdk/typescript/src';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import { summary, keyRule, reportKey } from './ui';

export default function Channels({ client, lang, session }: FeatureProps) {
  const { t, text } = summary(lang);
  const routes = useLoad(() => client.noticeChannels(), 'routes', lang);
  const route = (v: NotifyChannel) =>
    text(v.channel) +
    ' · ' +
    (v.backup ? t('备用', 'Backup') : t('主用', 'Primary'));
  const transport = (v: NotifyChannel) =>
    ({
      inbox: t('站内', 'Inbox'),
      relay: t('中继', 'Relay'),
      sender: t('已接入渠道', 'Sender'),
      smtp: 'SMTP',
    }[v.transport] ?? v.transport);
  return (
    <>
      <p className="yk-muted">
        {t(
          '账号与凭据由部署配置管理。发布公告时可以选择备用短信或邮件账号优先发送。',
          'Accounts and credentials are managed in deployment settings. You can prioritize a backup SMS or mail account when publishing.',
        )}
      </p>
      <LoadError request={routes} lang={lang} />
      <Rows<NotifyChannel>
        lang={lang}
        rows={routes.data?.items}
        total={routes.data?.items.length}
        loading={routes.loading}
        page={1}
        onChange={() => {}}
        rowKey={(v) => v.route}
        columns={[
          { title: t('渠道', 'Channel'), render: (_, v) => route(v) },
          { title: t('路由标识', 'Route'), dataIndex: 'route' },
          { title: t('投递方式', 'Transport'), render: (_, v) => transport(v) },
          {
            title: t('预设供应商', 'Configured vendor'),
            render: (_, v) => v.vendor || '—',
          },
          {
            title: t('自动回执', 'Automatic receipts'),
            render: (_, v) =>
              v.receipt ? <Tag color="success">{t('已启用', 'On')}</Tag> : '—',
          },
        ]}
        compact={(v) => (
          <>
            <p>
              {route(v)} · {v.route}
            </p>
            {transport(v)} {v.vendor}
          </>
        )}
      />
      {session.owner && routes.data && (
        <Mappings
          client={client}
          lang={lang}
          routes={routes.data.items.filter((v) => v.channel === 'sms')}
        />
      )}
    </>
  );
}
function Mappings({
  client,
  lang,
  routes,
}: Pick<FeatureProps, 'client' | 'lang'> & { routes: NotifyChannel[] }) {
  const { t } = summary(lang);
  const [page, move] = useState(1);
  const rows = useLoad(
    () =>
      client.listSMSMappings({
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    String(page),
    lang,
  );
  const [active, edit] = useState<SMSMapping>();
  const [form] = Form.useForm<SMSMapping>();
  const [word, search] = useState('');
  const binding = !!active && !active.revision;
  const catalog = useLoad(
    () =>
      binding
        ? client.noticeCatalog({ word, limit: 200 })
        : Promise.resolve(undefined),
    JSON.stringify([binding, word]),
    lang,
  );
  const published = catalog.data?.items ?? [];
  const { busy, run } = useAction(lang);
  const vendor = (value: string) =>
    value === 'aliyun'
      ? t('阿里云', 'Alibaba Cloud')
      : t('腾讯云', 'Tencent Cloud');
  const open = (v: SMSMapping) => {
    search('');
    edit(v);
    form.setFieldsValue(v);
  };
  const update = (v: SMSMapping) => (
    <Button type="link" onClick={() => open(v)}>
      {t('编辑映射', 'Edit mapping')}
    </Button>
  );
  const label = (v: SMSMapping) =>
    v.template + ' · v' + v.version + ' / ' + v.route;
  return (
    <>
      <div className="yk-toolbar">
        <span>{t('短信签名和模板', 'SMS signatures and templates')}</span>
        <Button
          className="yk-end"
          disabled={routes.length === 0}
          onClick={() =>
            open({
              route: routes[0].route,
              template: '',
              version: 1,
              vendor: routes[0].vendor || 'aliyun',
              signature: '',
              providerId: '',
              enabled: true,
              revision: 0,
              updatedAt: 0,
            })
          }
        >
          {t('绑定短信模板', 'Bind SMS template')}
        </Button>
      </div>
      <p className="yk-muted">
        {t(
          '按已发布版本绑定供应商审核通过的短信签名和模板编号。修改映射后，排队中的旧版本投递会停止。',
          'Bind an approved signature and provider ID to a published template version. Updates stop queued deliveries using the previous mapping.',
        )}
      </p>
      <LoadError request={rows} lang={lang} />
      <Rows<SMSMapping>
        lang={lang}
        page={page}
        onChange={move}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        rowKey={(v) => label(v)}
        columns={[
          {
            title: t('版本和路由', 'Version and route'),
            render: (_, v) => label(v),
          },
          {
            title: t('供应商', 'Provider'),
            render: (_, v) => vendor(v.vendor),
          },
          { title: t('签名', 'Signature'), dataIndex: 'signature' },
          { title: t('模板编号', 'Template ID'), dataIndex: 'providerId' },
          {
            title: t('状态', 'Status'),
            render: (_, v) =>
              v.enabled ? t('启用', 'Enabled') : t('停用', 'Disabled'),
          },
          {
            title: t('更新', 'Updated'),
            render: (_, v) => date(v.updatedAt, lang),
          },
          { title: t('操作', 'Actions'), render: (_, v) => update(v) },
        ]}
        compact={(v) => (
          <>
            <div>{label(v)}</div>
            <p>
              {vendor(v.vendor)} · {v.signature} / {v.providerId}
            </p>
            {update(v)}
          </>
        )}
      />
      {active && (
        <Modal
          open
          title={t('短信模板映射', 'SMS template mapping')}
          onCancel={() => edit(undefined)}
          okText={t('保存映射', 'Save mapping')}
          onOk={() => form.submit()}
          confirmLoading={busy}
        >
          <Form
            form={form}
            layout="vertical"
            initialValues={active}
            onFinish={(values) =>
              void run(async () => {
                await client.saveSMSMapping({ ...active, ...values });
                edit(undefined);
                move(1);
                rows.reload();
              }, t('映射已保存', 'Mapping saved'))
            }
          >
            <LoadError lang={lang} request={catalog} />
            <div className="yk-dialog-grid">
              <Form.Item
                name="route"
                label={t('短信路由', 'SMS route')}
                rules={[{ required: true }]}
              >
                <Select
                  disabled={!!active.revision}
                  options={routes.map((v) => ({
                    value: v.route,
                    label: v.route,
                  }))}
                />
              </Form.Item>
              <Form.Item
                name="vendor"
                label={t('供应商', 'Vendor')}
                rules={[{ required: true }]}
              >
                <Select
                  options={['aliyun', 'tencent'].map((v) => ({
                    value: v,
                    label: vendor(v),
                  }))}
                />
              </Form.Item>
              <Form.Item
                name="template"
                label={t('模板标识', 'Template key')}
                rules={[keyRule]}
              >
                {active.revision ? (
                  <Input disabled />
                ) : (
                  <Select
                    allowClear
                    showSearch={{
                      filterOption: false,
                      onSearch: (value) => {
                        const term = value.trim().slice(0, 80);
                        search(
                          term &&
                            t('报表提醒', 'Report reminder')
                              .toLowerCase()
                              .includes(term.toLowerCase())
                            ? reportKey
                            : term,
                        );
                      },
                    }}
                    loading={catalog.loading}
                    placeholder={t(
                      '选择已发布的模板',
                      'Choose a published template',
                    )}
                    options={published.map((v) => ({
                      value: v.key,
                      label:
                        (v.key === reportKey
                          ? t('报表提醒', 'Report reminder')
                          : v.key) +
                        ' · v' +
                        v.version,
                    }))}
                    onChange={(key) => {
                      const selected = published.find((v) => v.key === key);
                      if (selected)
                        form.setFieldValue('version', selected.version);
                    }}
                  />
                )}
              </Form.Item>
              <Form.Item
                name="version"
                label={t('已发布版本', 'Version')}
                rules={[{ required: true }]}
              >
                <InputNumber
                  min={1}
                  precision={0}
                  disabled={!!active.revision}
                />
              </Form.Item>
              <Form.Item
                name="signature"
                label={t('已审核签名', 'Approved signature')}
                rules={[{ required: true }]}
              >
                <Input maxLength={64} />
              </Form.Item>
              <Form.Item
                name="providerId"
                label={t('供应商模板编号', 'Provider template ID')}
                rules={[{ required: true, pattern: /^[a-zA-Z0-9_-]{1,96}$/ }]}
              >
                <Input maxLength={96} />
              </Form.Item>
            </div>
            <Form.Item
              name="enabled"
              label={t('启用映射', 'Enable mapping')}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}
