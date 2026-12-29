import { useEffect, useState } from 'react';
import {
  Alert, Button, Descriptions, Drawer, Flex, Form, Input, Modal, Popconfirm,
  QRCode, Select, Space, Spin, Tag,
} from 'antd';
import type {
  NewPayment, PaymentChannel, PaymentChannels, PaymentDetail, PaymentOrder, PaymentOrders,
} from '../../../../sdk/typescript/src';
import ChannelList from './Channels';
import type { FeatureProps } from '../shared';
import {
  date, Identifier, type Lang, LoadError, pageSize, Rows, tr, useAction, useLoad,
} from '../../system/shared';

const ordersURL = '/v1/payments/orders';
const states: Record<string, [string, string, string]> = {
  creating: ['创建待确认', 'Creation unconfirmed', 'orange'],
  pending: ['待支付', 'Pending', 'blue'],
  closing: ['关单待确认', 'Closing', 'orange'],
  closed: ['已关闭', 'Closed', 'default'],
  paid: ['已支付', 'Paid', 'green'],
  refunding: ['退款处理中', 'Refund pending', 'orange'],
  refunded: ['已退款', 'Refunded', 'default'],
  refund_failed: ['退款异常', 'Check refund', 'red'],
};
const providerNames: Record<string, string> = {
  alipay: 'Alipay', wechat_pay: 'WeChat Pay', qq_wallet: 'QQ Wallet',
  unionpay: 'UnionPay', jd_pay: 'JD Pay', paypal: 'PayPal',
  douyin_pay: 'Douyin Pay', stripe: 'Stripe', worldfirst: 'WorldFirst',
};
function channelName(c: PaymentChannel, lang: Lang) {
  return lang === 'zh-CN' ? c.name : providerNames[c.key] ?? c.name;
}
function status(key: string, lang: Lang) {
  const state = states[key];
  return state ? <Tag color={state[2]}>{tr(lang)(state[0], state[1])}</Tag> : key;
}
function money(row: { amount: number; currency: string }, lang: Lang) {
  return new Intl.NumberFormat(lang, {
    style: 'currency', currency: row.currency, currencyDisplay: 'code',
  }).format(row.amount / 100);
}
function toMinor(input: string) {
  const [integer, decimal = ''] = input.split('.');
  return Number(integer + decimal.padEnd(2, '0'));
}
type Draft = Omit<NewPayment, 'amount'> & { amount: string };

function NewOrder({ lang, channels, busy, close, submit }: {
  lang: Lang;
  channels: PaymentChannel[];
  busy: boolean;
  close(): void;
  submit(value: NewPayment): void;
}) {
  const t = tr(lang);
  const [form] = Form.useForm<Draft>();
  const key = Form.useWatch('provider', form);
  const provider = channels.find((c) => c.key === key);
  const required = { required: true, message: t('请填写此项', 'Required') };
  return (
    <Modal
      open title={t('创建支付订单', 'Create payment')}
      okText={t('创建订单', 'Create order')} onOk={() => form.submit()}
      confirmLoading={busy} onCancel={close} closable={!busy} mask={{ closable: !busy }}
      cancelButtonProps={{ disabled: busy }}
    >
      <Form<Draft>
        form={form} layout="vertical" disabled={busy} preserve={false}
        initialValues={{ provider: channels[0]?.key, currency: channels[0]?.currencies[0] }}
        onFinish={(input) => submit({ ...input, amount: toMinor(input.amount) })}
      >
        <Form.Item name="orderNo" label={t('业务单号', 'Order number')}
          extra={t('同一笔业务重试时请沿用原单号。', 'Keep this number when retrying the same order.')}
          rules={[required, {
            pattern: /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$/,
            message: t('以英文字母或数字开头，可含 . _ : -', 'Start with a letter or number. Symbols allowed are . _ : -'),
          }]}
        >
          <Input maxLength={64} autoComplete="off" />
        </Form.Item>
        <Form.Item name="subject" label={t('商品名称', 'Description')}
          rules={[required, { validator: (_, v: string) => {
            if (!v || (v === v.trim() && new TextEncoder().encode(v).length <= 120)) return Promise.resolve();
            return Promise.reject(new Error(t('不超过 120 字节，去掉首尾空格。', 'Use up to 120 bytes and trim outer spaces.')));
          } }]}
        >
          <Input maxLength={key === 'douyin_pay' ? 42 : 120} />
        </Form.Item>
        <Form.Item name="provider" label={t('支付渠道', 'Channel')} rules={[required]}>
          <Select
            options={channels.map((c) => ({
              value: c.key, label: channelName(c, lang) + (c.sandbox ? t(' · 沙箱', ' · Sandbox') : ''),
            }))}
            onChange={(value) => form.setFieldValue('currency', channels.find((c) => c.key === value)?.currencies[0])}
          />
        </Form.Item>
        {key === 'worldfirst' && (
          <Form.Item name="buyerId" label={t('平台买家编号', 'Buyer ID')}
            extra={t('使用买家在业务平台的唯一编号。', 'Use the buyer’s unique ID on your platform.')}
            rules={[required, { pattern: /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$/ }]}
          >
            <Input maxLength={64} />
          </Form.Item>
        )}
        {key === 'qq_wallet' && (
          <Form.Item name="buyerIp" label={t('付款端 IPv4 地址', 'Payer IPv4 address')}
            rules={provider?.mode === 'direct' ? [required] : []} extra={t('只用于提交本次请求。', 'Only sent with this request.')}
          >
            <Input maxLength={15} />
          </Form.Item>
        )}
        <Flex gap={12}>
          <Form.Item name="currency" label={t('币种', 'Currency')} rules={[required]}>
            <Select style={{ minWidth: 108 }} options={provider?.currencies.map((value) => ({ value }))} />
          </Form.Item>
          <Form.Item name="amount" label={t('金额', 'Amount')} style={{ flex: 1 }}
            extra={provider && t('单笔上限 ', 'Maximum ') + (provider.limit.maximum / 100).toFixed(2)}
            rules={[required, {
              pattern: /^(?!0(?:\.0{1,2})?$)(?:0|[1-9]\d{0,5})(?:\.\d{1,2})?$/,
              message: t('请输入 0.01 到 999999.99 之间的金额，最多两位小数。', 'Use 0.01–999999.99 with at most two decimal places.'),
            }, { validator: (_, v: string) => provider && v && toMinor(v) > provider.limit.maximum ?
              Promise.reject(new Error(t('超过当前渠道单笔上限', 'Above channel limit'))) : Promise.resolve() }]}
          >
            <Input inputMode="decimal" placeholder="0.00" maxLength={9} />
          </Form.Item>
        </Flex>
      </Form>
    </Modal>
  );
}

function Checkout({ order, lang }: { order: PaymentOrder; lang: Lang }) {
  const t = tr(lang);
  const url = order.checkout;
  if (!url || order.status !== 'pending') return null;
  if (order.provider === 'douyin_pay' && url.startsWith('{')) {
    return (
      <Form.Item label={t('抖音小程序收银台参数', 'Douyin mini app checkout parameters')}>
        <Input.TextArea value={url} readOnly rows={3} />
      </Form.Item>
    );
  }
  const secure = url.startsWith('https://');
  if (!secure && !url.startsWith('weixin://wxpay/bizpayurl')) return null;
  const native = ['alipay', 'wechat_pay', 'qq_wallet', 'unionpay', 'jd_pay'].includes(order.provider);
  return (
    <Flex gap={12} align="center" wrap>
      {native && url.length < 1500 && <QRCode value={url} size={156} />}
      {secure && (
        <Button href={url} target="_blank" rel="noopener noreferrer">
          {t('打开收银台', 'Open checkout')}
        </Button>
      )}
    </Flex>
  );
}

function Detail({ id, lang, call, channels, can, refresh, close }: {
  id: string;
  lang: Lang;
  call: FeatureProps['call'];
  can: FeatureProps['can'];
  channels: PaymentChannel[];
  refresh(): void;
  close(): void;
}) {
  const t = tr(lang);
  const path = ordersURL + '/' + encodeURIComponent(id);
  const request = useLoad(() => call<PaymentDetail>(path), path, lang);
  const { busy, run } = useAction(lang);
  const order = request.data?.order;
  const channel = channels.find((c) => c.key === order?.provider);
  const active = channel && channel.mode !== 'disabled';
  const operations: Record<string, string> = {
    create: t('下单', 'Create'), query: t('查单', 'Query'), close: t('关单', 'Close'),
    refund: t('退款', 'Refund'), query_refund: t('查退款', 'Refund query'),
  };
  const results: Record<string, string> = {
    reserved: t('已提交', 'Reserved'), confirmed: t('已更新', 'Updated'),
    unchanged: t('状态未变', 'Unchanged'), unverified: t('校验失败', 'Verification failed'),
    unconfirmed: t('待渠道确认', 'Unconfirmed'),
  };
  function act(op: 'sync' | 'close' | 'refund') {
    if (!order) return;
    return run(async () => {
      try {
        await call<PaymentOrder>(path + '/' + op, op === 'sync' ? {} : { revision: order.revision });
      } finally {
        request.reload();
        refresh();
      }
    });
  }
  const ref = (v?: string) => v ? <Identifier lang={lang} value={v} full /> : '—';
  return (
    <Drawer title={t('订单详情', 'Payment details')} open onClose={close} size="large">
      <LoadError request={request} lang={lang} />
      {!order && request.loading && <Spin />}
      {order && (
        <Flex vertical gap={16}>
          <Flex gap={8} align="center" wrap>
            <span>{money(order, lang)}</span>{status(order.status, lang)}
            {channel?.sandbox && <Tag color="orange">{t('沙箱', 'Sandbox')}</Tag>}
            <Button onClick={request.reload} disabled={busy}>{t('刷新记录', 'Refresh history')}</Button>
          </Flex>
          <Checkout lang={lang} order={order} />
          <Descriptions bordered column={1} size="small">
            <Descriptions.Item label={t('业务单号', 'Order number')}>{ref(order.orderNo)}</Descriptions.Item>
            <Descriptions.Item label={t('商品名称', 'Description')}>{order.subject}</Descriptions.Item>
            <Descriptions.Item label={t('支付渠道', 'Channel')}>
              {channel ? channelName(channel, lang) : order.provider}
            </Descriptions.Item>
            <Descriptions.Item label={t('支付单号', 'Payment ID')}>{ref(order.id)}</Descriptions.Item>
            <Descriptions.Item label={t('渠道订单号', 'Provider order')}>{ref(order.providerOrder)}</Descriptions.Item>
            <Descriptions.Item label={t('支付流水', 'Transaction')}>{ref(order.transaction)}</Descriptions.Item>
            {order.refundId && (
              <Descriptions.Item label={t('退款单号', 'Refund ID')}>{ref(order.refundId)}</Descriptions.Item>
            )}
            {order.refundRequestedAt && (
              <Descriptions.Item label={t('申请退款时间', 'Refund requested')}>{date(order.refundRequestedAt, lang)}</Descriptions.Item>
            )}
            {order.refundRef && (
              <Descriptions.Item label={t('退款流水', 'Refund reference')}>{ref(order.refundRef)}</Descriptions.Item>
            )}
            <Descriptions.Item label={t('创建人', 'Created by')}>{ref(order.createdBy)}</Descriptions.Item>
            <Descriptions.Item label={t('创建时间', 'Created')}>{date(order.createdAt, lang)}</Descriptions.Item>
            <Descriptions.Item label={t('最后更新', 'Updated')}>{date(order.updatedAt, lang)}</Descriptions.Item>
          </Descriptions>
          <span>{t('收支明细', 'Ledger')}</span>
          {!request.data?.entries.length && <span className="yk-muted">{t('暂无已确认流水', 'No confirmed entries')}</span>}
          {request.data?.entries.map((entry) => (
            <Flex vertical key={entry.kind} gap={4}>
              <Space wrap>
                <Tag color={entry.kind === 'payment' ? 'green' : 'default'}>
                  {entry.kind === 'payment' ? t('收款', 'Payment') : t('退款', 'Refund')}
                </Tag>
                {money(entry, lang)}
                <span className="yk-muted">{date(entry.createdAt, lang)}</span>
              </Space>
              {ref(entry.reference)}
            </Flex>
          ))}
          {['creating', 'closing', 'refunding'].includes(order.status) && (
            <Alert showIcon type="info" title={t('结果尚未确定，请按原支付单号查询。', 'Result pending. Query the existing order.')} />
          )}
          {order.status === 'refund_failed' && (
            <Alert showIcon type="warning" title={t('退款未确认，请核对商户平台后重新查询。', 'Check the merchant portal before querying this refund again.')} />
          )}
          {active && (
            <Flex wrap gap={8}>
              {can('payments.sync') && !['closed', 'refunded'].includes(order.status) && (
                order.provider === 'paypal' && order.status === 'pending' && channel.mode === 'direct' ? (
                  <Popconfirm title={t('将对买家已批准的 PayPal 订单执行扣款，继续吗？', 'Capture this PayPal payment if the buyer approved it?')}
                    onConfirm={() => act('sync')}>
                    <Button type="primary" disabled={busy}>{t('查询并确认收款', 'Check and capture')}</Button>
                  </Popconfirm>
                ) : (
                  <Button type="primary" loading={busy} onClick={() => void act('sync')}>
                    {t('查询渠道状态', 'Check status')}
                  </Button>
                )
              )}
              {channel.canClose && can('payments.close') && ['pending', 'closing'].includes(order.status) && (
                <Popconfirm title={t('确认关闭未支付订单？', 'Close this unpaid order?')} onConfirm={() => act('close')}>
                  <Button disabled={busy}>{t('关闭订单', 'Close order')}</Button>
                </Popconfirm>
              )}
              {can('payments.refund') && (order.status === 'paid' || (order.status === 'refunding' && !order.refundRef)) && (
                <Popconfirm
                  title={t('确认原路全额退款？', 'Issue a full refund?')}
                  description={order.orderNo + ' · ' + money(order, lang)}
                  okText={t('确认退款', 'Confirm refund')} okButtonProps={{ danger: true }}
                  onConfirm={() => act('refund')}
                >
                  <Button danger disabled={busy}>
                    {order.status === 'paid' ? t('全额退款', 'Full refund') : t('原单重试退款', 'Retry this refund')}
                  </Button>
                </Popconfirm>
              )}
            </Flex>
          )}
          <details>
            <summary>{t('处理记录', 'Activity')} · {request.data?.activity.length ?? 0}</summary>
            <span className="yk-muted">{t('仅显示最近 100 条。实际入账以收支明细为准。', 'Latest 100 activities. Refer to the ledger for booked amounts.')}</span>
            {request.data?.activity.map((step) => <Flex key={step.number} wrap gap={6} align="center" style={{ marginBlock: 8 }}>
              <span>#{step.number}</span>
              <span>{step.source === 'notification' ? t('渠道通知', 'Callback') : t('后台操作', 'Operator')}</span>
              <span>{operations[step.operation] ?? step.operation} · {results[step.result] ?? step.result}</span>
              {status(step.status, lang)}
              <span className="yk-muted">{date(step.createdAt, lang)}</span>
              {step.traceId && can('observability.diagnose') && <a href={'#/observability?trace=' + step.traceId}>{t('调用链路', 'Trace')}</a>}
            </Flex>)}
          </details>
        </Flex>
      )}
    </Drawer>
  );
}

export default function Payments({ call, lang, can, params: links }: FeatureProps) {
  const t = tr(lang);
  const [editing, setEditing] = useState(false);
  const [showChannels, setShowChannels] = useState(false);
  const [selected, setSelected] = useState<string>();
  const linked = links?.get('id');
  useEffect(() => { setSelected(linked && /^P[0-9a-f]{30}$/.test(linked) ? linked : undefined); }, [linked]);
  const [query, setQuery] = useState({ page: 1, orderNo: '', status: '', provider: '' });
  const { busy, run } = useAction(lang);
  const channels = useLoad(() => call<PaymentChannels>('/v1/payments/channels'), 'payment-channels', lang);
  const params = new URLSearchParams({ offset: String((query.page - 1) * pageSize), limit: String(pageSize) });
  if (query.provider) params.set('provider', query.provider);
  if (query.status) params.set('status', query.status);
  if (query.orderNo) params.set('orderNo', query.orderNo);
  const path = ordersURL + '?' + params.toString();
  const orders = useLoad(() => call<PaymentOrders>(path), path, lang);
  const all = channels.data?.items ?? [];
  const available = all.filter((item) => item.mode !== 'disabled' && !item.limit.paused);
  const channel = (key: string) => all.find((c) => c.key === key);
  function provider(key: string) {
    const item = channel(key);
    return item ? channelName(item, lang) : key;
  }
  const detail = (row: PaymentOrder) => (
    <Button type="link" onClick={() => setSelected(row.id)}>{t('订单详情', 'Details')}</Button>
  );
  const create = (draft: NewPayment) => void run(async () => {
    try {
      const row = await call<PaymentOrder>(ordersURL, draft);
      setEditing(false);
      setSelected(row.id);
    } finally {
      orders.reload();
    }
  });
  return (
    <>
      <div className="yk-toolbar">
        <Input.Search
          allowClear maxLength={64} placeholder={t('输入完整业务单号', 'Exact order number')}
          style={{ width: 210 }} onSearch={(v) => setQuery({ ...query, orderNo: v.trim(), page: 1 })}
        />
        <Select
          aria-label={t('支付渠道', 'Payment channel')} style={{ width: 150 }} value={query.provider}
          options={[{ value: '', label: t('全部渠道', 'All channels') },
            ...all.map((c) => ({ value: c.key, label: channelName(c, lang) }))]}
          onChange={(provider) => setQuery({ ...query, provider, page: 1 })}
        />
        <Select
          aria-label={t('订单状态', 'Order status')} style={{ width: 150 }} value={query.status}
          options={[{ value: '', label: t('全部状态', 'All statuses') },
            ...Object.entries(states).map(([value, labels]) => ({ value, label: t(labels[0], labels[1]) }))]}
          onChange={(status) => setQuery({ ...query, status, page: 1 })}
        />
        <Button onClick={() => { orders.reload(); channels.reload(); }}>{t('刷新', 'Refresh')}</Button>
        <Button className="yk-end" onClick={() => setShowChannels(true)}>
          {t('支付渠道', 'Channels')} ({available.length}/{all.length})
        </Button>
        {can('payments.create') && (
          <Button type="primary" disabled={!available.length} onClick={() => setEditing(true)}>
            {t('创建订单', 'Create order')}
          </Button>
        )}
      </div>
      <LoadError request={channels} lang={lang} />
      <LoadError request={orders} lang={lang} />
      {channels.data && !available.length && (
        <Alert type="info" showIcon title={t('暂无渠道可接收新订单，仍可查看历史订单。', 'No channels are accepting new orders. Previous orders remain available.')} />
      )}
      <Rows<PaymentOrder>
        lang={lang} loading={orders.loading} rows={orders.data?.items} rowKey={(row) => row.id}
        page={query.page} total={orders.data?.total} onChange={(page) => setQuery({ ...query, page })}
        width={970}
        columns={[
          { title: t('业务单号', 'Order number'), render: (_, row) => <Identifier value={row.orderNo} lang={lang} />, width: 200 },
          { title: t('商品名称', 'Description'), dataIndex: 'subject', ellipsis: true },
          { title: t('渠道', 'Channel'), render: (_, row) => provider(row.provider), width: 120 },
          { title: t('金额', 'Amount'), render: (_, row) => money(row, lang), width: 152, align: 'right' },
          { title: t('状态', 'Status'), render: (_, row) => status(row.status, lang), width: 138 },
          { title: t('创建时间', 'Created'), render: (_, row) => date(row.createdAt, lang), width: 172 },
          { title: t('操作', 'Action'), render: (_, row) => detail(row), width: 105 },
        ]}
        compact={(row) => (
          <>
            <Flex justify="space-between" wrap gap={8}>{row.subject}{status(row.status, lang)}</Flex>
            <Identifier value={row.orderNo} lang={lang} />
            <p>{provider(row.provider)} · {money(row, lang)}</p>
            <Flex justify="space-between" align="center" wrap>
              <span className="yk-muted">{date(row.createdAt, lang)}</span>{detail(row)}
            </Flex>
          </>
        )}
      />
      {showChannels && <ChannelList items={all} lang={lang} can={can} call={call} request={channels} name={channelName} close={() => setShowChannels(false)} />}
      {editing && available.length > 0 && <NewOrder lang={lang} channels={available} busy={busy} close={() => setEditing(false)} submit={create} />}
      {selected && (
        <Detail id={selected} channels={all} lang={lang}
          call={call} can={can} refresh={orders.reload} close={() => setSelected(undefined)} />
      )}
    </>
  );
}
