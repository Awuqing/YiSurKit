import { useState } from 'react';
import { Button, Form, Input, Modal, Popconfirm, Select } from 'antd';
import type {
  PushDevice,
  PushRegistration,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import { date, tr, useAction } from '../../system/shared';

export function PushDevices({
  client,
  lang,
  devices,
  enabled,
  changed,
}: Pick<FeatureProps, 'client' | 'lang'> & {
  devices: PushDevice[];
  enabled: boolean;
  changed: () => void;
}) {
  const t = tr(lang);
  const [edit, open] = useState<Partial<PushDevice>>();
  const { run, busy } = useAction(lang);
  return (
    <>
      <div className="yk-toolbar">
        <span>
          {t('移动推送设备', 'Push devices')} · {devices.length}/8
        </span>
        {enabled && (
          <Button
            className="yk-end"
            disabled={busy || devices.length >= 8}
            onClick={() => open({ platform: 'android' })}
          >
            {t('添加推送设备', 'Add device')}
          </Button>
        )}
      </div>
      <p className="yk-muted">
        {t(
          '请在上方通知规则中勾选移动推送。每台设备单独投递，标识只在新增或更新时输入。',
          'Enable push in the rules above. Devices receive separate deliveries. Tokens remain hidden after registration.',
        )}
      </p>
      {devices.map((d) => (
        <div className="yk-toolbar" key={d.id}>
          <div>
            {d.name} · {d.platform}
            <div className="yk-muted">{date(d.updatedAt, lang)}</div>
          </div>
          <div className="yk-end">
            {enabled && (
              <Button type="link" disabled={busy} onClick={() => open(d)}>
                {t('更新标识', 'Update token')}
              </Button>
            )}
            <Popconfirm
              title={t(
                '不再向本设备推送消息？',
                'Stop notifications to this device?',
              )}
              onConfirm={() =>
                void run(async () => {
                  await client.revokePushDevice(d.id, { revision: d.revision });
                  changed();
                })
              }
            >
              <Button danger type="link" disabled={busy}>
                {t('移除推送设备', 'Remove device')}
              </Button>
            </Popconfirm>
          </div>
        </div>
      ))}
      {edit && (
        <Modal
          open
          title={t('绑定推送设备', 'Register a device')}
          onCancel={() => open(undefined)}
          okText={t('确认绑定', 'Register')}
          okButtonProps={{
            form: 'kit-push-register',
            htmlType: 'submit',
            loading: busy,
          }}
        >
          <Form<PushRegistration>
            layout="vertical"
            id="kit-push-register"
            initialValues={edit}
            onFinish={(values) =>
              void run(async () => {
                await client.registerPushDevice({
                  ...values,
                  id: edit.id,
                  revision: edit.revision,
                });
                open(undefined);
                changed();
              }, t('推送设备已保存', 'Device saved'))
            }
          >
            <Form.Item
              name="name"
              label={t('设备名称', 'Device name')}
              rules={[{ required: true, max: 48, whitespace: true }]}
            >
              <Input />
            </Form.Item>
            <Form.Item
              name="platform"
              label={t('设备平台', 'Platform')}
              rules={[{ required: true }]}
            >
              <Select
                options={['android', 'ios', 'web', 'other'].map((value) => ({
                  value,
                  label:
                    value === 'other'
                      ? t('其他', 'Other')
                      : value === 'ios'
                      ? 'iOS'
                      : value === 'web'
                      ? 'Web'
                      : 'Android',
                }))}
              />
            </Form.Item>
            <Form.Item
              name="token"
              label={t('新推送标识', 'New push token')}
              rules={[{ required: true, max: 1024, whitespace: true }]}
            >
              <Input.Password autoComplete="off" />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}
