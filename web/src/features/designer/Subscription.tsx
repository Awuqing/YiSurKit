import { Button, Checkbox, Form, Input, Modal, Select, Typography } from 'antd';
import { useState } from 'react';
import type { DesignerCatalog, DesignerItem, DesignerSubscription } from '../../../../sdk/typescript/src';
import { date, tr, useAction } from '../../system/shared';
import { summary } from '../messages/ui';
import { timezones } from '../shared';
import type { Basic } from './model';

type Props = Basic & { item: DesignerItem; catalog: DesignerCatalog; messagePath?: string };

export function Subscription({ item, client, lang, catalog, messagePath }: Props) {
  const t = tr(lang);
  const [open, show] = useState(false);
  const [current, setCurrent] = useState(item);
  const { busy, run } = useAction(lang);
  const available = catalog.reminders ?? [];
  const settings = current.subscription;
  const frequencies = [
    { value: 60, label: t('每小时', 'Hourly') },
    { value: 1440, label: t('每天', 'Daily') },
    { value: 10080, label: t('每周', 'Weekly') },
  ];
  const save = (input: DesignerSubscription) =>
    void run(
      async () => {
        const { minutes, at, timezone, weekday, reminders } = input;
        await client.designerSubscribe(item.key, {
          minutes,
          ...(minutes >= 1440 ? { at, timezone } : {}),
          ...(minutes === 10080 ? { weekday } : {}),
          ...(minutes && reminders?.length ? { reminders } : {}),
        });
        const data = await client.designerCatalog();
        const next = data.items.find((v) => v.key === item.key);
        if (next) setCurrent(next);
        show(false);
      },
      input.minutes ? t('订阅设置已保存', 'Subscription saved') : t('已取消订阅', 'Unsubscribed'),
    );

  return (
    <>
      <Button className="ds-end" onClick={() => show(true)}>
        {current.minutes ? t('管理订阅', 'Manage subscription') : t('订阅报表', 'Subscribe')}
      </Button>
      {open && (
        <Modal
          open
          title={t('订阅报表', 'Subscribe to report')}
          width={480}
          onCancel={() => show(false)}
          closable={!busy}
          mask={{ closable: !busy }}
          keyboard={!busy}
          footer={[
            current.minutes ? (
              <Button key="stop" disabled={busy} onClick={() => save({ minutes: 0 })}>
                {t('取消订阅', 'Unsubscribe')}
              </Button>
            ) : null,
            <Button key="back" disabled={busy} onClick={() => show(false)}>
              {t('取消', 'Cancel')}
            </Button>,
            <Button key="save" type="primary" htmlType="submit" form="designer-subscription" loading={busy}>
              {t('保存', 'Save')}
            </Button>,
          ]}
        >
          <Form<DesignerSubscription>
            layout="vertical"
            id="designer-subscription"
            disabled={busy}
            onFinish={save}
            initialValues={{
              minutes: current.minutes || 1440,
              at: settings?.at || '09:00',
              weekday: settings?.weekday || 1,
              timezone:
                settings?.timezone || catalog.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone,
              reminders: settings?.reminders?.filter((k) => available.includes(k)) ?? [],
            }}
          >
            {!!current.nextAt && (
              <Typography.Paragraph type="secondary">
                {current.retrying
                  ? t('上次生成失败，将重试', 'Retry scheduled')
                  : t('下次生成', 'Next report')}
                {' · '}
                {date(current.nextAt, lang)}
              </Typography.Paragraph>
            )}
            <Form.Item name="minutes" label={t('发送频率', 'Frequency')}>
              <Select options={frequencies} />
            </Form.Item>
            <Form.Item noStyle shouldUpdate>
              {({ getFieldValue }) => {
                const minutes = getFieldValue('minutes');
                if (minutes === 60) return null;
                return (
                  <>
                    {minutes === 10080 && (
                      <Form.Item name="weekday" label={t('星期', 'Day of week')} rules={[{ required: true }]}>
                        <Select
                          options={(lang === 'zh-CN'
                            ? ['周一', '周二', '周三', '周四', '周五', '周六', '周日']
                            : ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday']
                          ).map((label, i) => ({ label, value: i + 1 }))}
                        />
                      </Form.Item>
                    )}
                    <div className="yk-dialog-grid">
                      <Form.Item name="at" label={t('时间', 'Time')} rules={[{ required: true }]}>
                        <Input type="time" />
                      </Form.Item>
                      <Form.Item name="timezone" label={t('时区', 'Time zone')} rules={[{ required: true }]}>
                        <Select
                          showSearch={{ optionFilterProp: 'label' }}
                          options={timezones().map((value) => ({ value, label: value }))}
                        />
                      </Form.Item>
                    </div>
                  </>
                );
              }}
            </Form.Item>
            {!!available.length && (
              <Form.Item name="reminders" label={t('额外提醒', 'Additional reminders')}>
                <Checkbox.Group options={summary(lang).options(available)} />
              </Form.Item>
            )}
            {!!settings?.reminders?.some((k) => !available.includes(k)) && (
              <Typography.Paragraph type="warning">
                {t(
                  '部分提醒渠道已不可用，保存后将移除。',
                  'Unavailable channels will be removed when you save.',
                )}
              </Typography.Paragraph>
            )}
            <Typography.Text type="secondary">
              {t(
                '摘要发到站内收件箱，其他渠道只提醒你查看。',
                'The digest stays in your inbox. Other channels send a reminder only.',
              )}
              {messagePath && (
                <a href={'#' + messagePath + '?tab=preferences'}>
                  {t('通知偏好', 'Notification preferences')}
                </a>
              )}
            </Typography.Text>
          </Form>
        </Modal>
      )}
    </>
  );
}
