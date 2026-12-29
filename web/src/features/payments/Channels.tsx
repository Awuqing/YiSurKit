import { useState } from 'react';
import { Alert, Button, Descriptions, Drawer, Flex, Form, InputNumber, Modal, Switch, Tag } from 'antd';
import type { PaymentChannel, PaymentLimit } from '../../../../sdk/typescript/src';
import { LoadError, tr, useAction, type Lang } from '../../system/shared';
import type { FeatureProps } from '../shared';

type Options = Pick<FeatureProps, 'lang' | 'call' | 'can'> & {
  items: PaymentChannel[];
  name(item: PaymentChannel, lang: Lang): string;
  request: { error?: string; reload(): void };
  close(): void;
};

function Guide({ item, lang }: { item: PaymentChannel; lang: Lang }) {
  const t = tr(lang);
  const demo = (mode: 'gateway' | 'direct', fields: string[]) => JSON.stringify({
    [item.key]: {
      mode, ...Object.fromEntries(fields.map((key) => [key, '<' + key + '>'])),
      currencies: [mode === 'direct' ? item.directCurrencies[0] : 'CNY'],
      ...(mode === 'gateway' || item.directSandbox ? { sandbox: true } : {}),
    },
  }, null, 2);
  return (
    <details style={{ marginBlock: 8 }}>
      <summary>{t('接入说明', 'Integration guide')} · {item.key}</summary>
      <div className="yk-stack" style={{ overflowWrap: 'anywhere' }}>
        <div>{t('回调路径', 'Callback path')} <code>{item.notifyPath}</code></div>
        {item.directFields.length > 0 ? <>
          <div>{t('直连支持', 'Direct support')} · {item.directCurrencies.join(' / ')} ·
            {item.directClose ? t('支持主动关单', 'Close supported') : t('不支持主动关单', 'No manual close')}
          </div>
          {!item.directSandbox && <Alert type="warning" showIcon
            title={t('本直连接口仅适用于正式商户。', 'This direct integration requires production credentials.')} />}
          {['worldfirst', 'unionpay'].includes(item.key) && <span>{t(
            '请由商户核对环境对应的渠道端点，沙箱标记不会切换外部域名。',
            'Use your contracted test endpoint. The sandbox flag does not switch custom endpoints.',
          )}</span>}
          <details>
            <summary>{t('直连配置示例', 'Direct configuration example')}</summary>
            <pre style={{ whiteSpace: 'pre-wrap' }}>{demo('direct', item.directFields)}</pre>
          </details>
        </> : <Alert showIcon type="info" title={t(
          '京东支付需使用已签约的商户网关，由网关完成原生请求和验签。',
          'JD Pay requires a contracted gateway to handle native calls and verification.',
        )} />}
        <details>
          <summary>{t('商户网关配置示例', 'Gateway configuration example')}</summary>
          <pre style={{ whiteSpace: 'pre-wrap' }}>{demo('gateway', ['merchantId', 'endpoint', 'secret'])}</pre>
        </details>
      </div>
    </details>
  );
}

export default function Channels({ items, lang, can, call, request, name, close }: Options) {
  const t = tr(lang);
  const [active, edit] = useState<PaymentChannel>();
  const [form] = Form.useForm<PaymentLimit>();
  const { run, busy } = useAction(lang);
  return (
    <Drawer open title={t('支付渠道', 'Payment channels')} onClose={close} size="large">
      <p className="yk-muted">
        {t('在服务端配置公网 HTTPS 基址和渠道凭据。示例只含占位符，禁止把真实密钥粘贴到浏览器。',
          'Configure the public HTTPS origin and channel credentials on the server. Examples use placeholders only.')}
      </p>
      <p style={{ overflowWrap: 'anywhere' }}><code>YISURKIT_PAYMENT_PUBLIC_ORIGIN</code> · <code>YISURKIT_PAYMENT_PROVIDERS</code></p>
      <LoadError request={request} lang={lang} />
      <Descriptions column={1} bordered size="small">
        {items.map((item) => (
          <Descriptions.Item key={item.key} label={name(item, lang)}>
            <Flex gap={4} wrap align="center">
              <Tag color={item.mode === 'disabled' ? 'default' : 'blue'}>
                {item.mode === 'direct' ? t('直连', 'Direct') :
                  item.mode === 'gateway' ? t('商户网关', 'Merchant gateway') : t('未启用', 'Disabled')}
              </Tag>
              {item.sandbox && <Tag color="orange">{t('沙箱', 'Sandbox')}</Tag>}
              {item.limit.paused && <Tag color="red">{t('暂停收款', 'Paused')}</Tag>}
              {item.currencies.join(' · ')}
              {item.mode !== 'disabled' && !item.canClose && <span className="yk-muted">{t('不支持主动关单', 'No manual close')}</span>}
            </Flex>
            <Guide item={item} lang={lang} />
            <Flex align="center" wrap gap={6}>
              <span>{t('单笔上限 ', 'Maximum ') + (item.limit.maximum / 100).toFixed(2)}</span>
              {can('payments.manage') && <Button size="small" onClick={() => edit(item)}>
                {t('收款设置', 'Collection settings')}
              </Button>}
            </Flex>
          </Descriptions.Item>
        ))}
      </Descriptions>
      {active && <Modal open title={name(active, lang) + t(' · 收款设置', ' · Collection settings')}
        confirmLoading={busy} onOk={() => form.submit()} onCancel={() => edit(undefined)}
        okText={t('保存设置', 'Save settings')}>
        <Form<PaymentLimit> form={form} layout="vertical" clearOnDestroy initialValues={active.limit}
          onFinish={(v) => void run(async () => {
            await call('/v1/payments/channels/' + active.key, { ...v, revision: active.limit.revision }, 'PUT');
            edit(undefined); request.reload();
          }, t('收款策略已更新', 'Settings saved'))}>
          <Form.Item name="paused" label={t('暂停新订单收款', 'Pause new orders')} valuePropName="checked"><Switch /></Form.Item>
          <Form.Item name="maximum" label={t('单笔上限（最小货币单位）', 'Maximum per order (minor units)')}
            rules={[{ required: true }]} extra={t('各币种使用相同数值。100 表示 1.00 元或 1.00 美元。', '100 means 1.00 in each supported currency.')}>
            <InputNumber precision={0} min={1} max={99999999} />
          </Form.Item>
          <Alert showIcon type="info" title={t(
            '只影响新订单，原有订单仍可支付、查单、关单和退款。收款设置不能启用未配置的渠道。',
            'Only new orders are affected. Existing orders remain payable. Enabling a channel requires server credentials.',
          )} />
        </Form>
      </Modal>}
    </Drawer>
  );
}
