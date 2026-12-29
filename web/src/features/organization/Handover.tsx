import { useState } from 'react';
import { Button, Checkbox, Drawer, Form, Input, Popconfirm, Spin } from 'antd';
import type {
  HandoverPlan,
  HandoverRecord,
} from '../../../../sdk/typescript/src';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import { People } from '../People';

type Props = Pick<FeatureProps, 'client' | 'lang'>;
function category(lang: Props['lang'], key: string) {
  const t = tr(lang);
  const labels: Record<string, string> = {
    tickets: t('未结工单', 'Active tickets'),
    articles: t('文章管理权', 'Article ownership'),
    documents: t('表单与报表', 'Forms and reports'),
    leaders: t('负责人安排', 'Team leadership'),
    files: t('个人文件', 'Private files'),
  };
  return labels[key] || key;
}

export default function Handover({ client, lang }: Props) {
  const t = tr(lang);
  const [current, go] = useState(1);
  const [open, show] = useState(false);
  const q = useLoad(
    () =>
      client.handovers({ limit: pageSize, offset: (current - 1) * pageSize }),
    String(current),
    lang
  );
  const contents = (v: HandoverRecord) =>
    v.groups.map((g) => category(lang, g.kind) + ' × ' + g.count).join(' · ') +
    (v.disabled ? ' · ' + t('已停用原账号', 'Account disabled') : '');
  const names = (r: HandoverRecord) => r.sourceName + ' → ' + r.targetName;
  return (
    <>
      <div className="yk-toolbar">
        <Button type="primary" onClick={() => show(true)}>
          {t('发起交接', 'New handover')}
        </Button>
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<HandoverRecord>
        lang={lang}
        rows={q.data?.items}
        rowKey={(v) => v.id}
        page={current}
        total={q.data?.total}
        onChange={go}
        loading={q.loading}
        columns={[
          {
            title: t('交接人 → 接收人', 'From → To'),
            render: (_, r) => names(r),
          },
          {
            title: t('交接内容', 'Transferred'),
            render: (_, r) => contents(r),
          },
          { title: t('原因', 'Reason'), dataIndex: 'reason' },
          { title: t('操作人', 'Operator'), dataIndex: 'actor' },
          {
            title: t('时间', 'Time'),
            render: (_, v) => date(v.createdAt, lang),
          },
        ]}
        compact={(v) => (
          <>
            <div>{names(v)}</div>
            <div>{contents(v)}</div>
            <div>{v.reason}</div>
            <div className="yk-muted">
              {v.actor} · {date(v.createdAt, lang)}
            </div>
          </>
        )}
      />
      {open && (
        <Transfer
          client={client}
          lang={lang}
          close={() => show(false)}
          done={() => {
            show(false);
            go(1);
            q.reload();
          }}
        />
      )}
    </>
  );
}

function Transfer({
  client,
  lang,
  close,
  done,
}: Props & { close: () => void; done: () => void }) {
  const t = tr(lang);
  const [source, from] = useState('');
  const [target, to] = useState('');
  const { run, busy } = useAction(lang);
  const q = useLoad<HandoverPlan | undefined>(
    async () =>
      source && target ? client.handoverPreview({ source, target }) : undefined,
    JSON.stringify([source, target]),
    lang
  );
  return (
    <Drawer
      open
      size={510}
      title={t('发起交接', 'New handover')}
      onClose={busy ? undefined : close}
      closable={!busy}
    >
      <Form layout="vertical" disabled={busy}>
        <Form.Item label={t('交接人', 'From')} htmlFor="from-person">
          <People
            id="from-person"
            client={client}
            lang={lang}
            allowDisabled
            omitOwner
            value={source}
            onChange={(v) => {
              from(typeof v === 'string' ? v : '');
              if (v === target) to('');
            }}
          />
        </Form.Item>
        <Form.Item label={t('接收人', 'To')} htmlFor="to-person">
          <People
            id="to-person"
            client={client}
            lang={lang}
            value={target}
            exclude={source}
            onChange={(v) => to(typeof v === 'string' ? v : '')}
          />
        </Form.Item>
        <LoadError lang={lang} request={q} />
        {q.loading && source && target && <Spin />}
        {q.data && (
          <Confirm
            key={q.data.stamp}
            lang={lang}
            plan={q.data}
            busy={busy}
            reload={q.reload}
            save={(kinds, disable, reason) =>
              run(async () => {
                await client.handover({
                  source,
                  target,
                  kinds,
                  disable,
                  reason,
                  stamp: q.data!.stamp,
                });
                done();
              }, t('交接完成', 'Handover complete'))
            }
          />
        )}
      </Form>
    </Drawer>
  );
}

function Confirm({
  plan,
  lang,
  busy,
  save,
  reload,
}: Pick<Props, 'lang'> & {
  plan: HandoverPlan;
  busy: boolean;
  reload: () => void;
  save: (kinds: string[], disable: boolean, reason: string) => void;
}) {
  const t = tr(lang);
  const [selected, pick] = useState<string[]>([]);
  const [disable, check] = useState(false);
  const [reason, note] = useState('');
  const complete =
    !plan.disabled &&
    plan.groups.length === selected.length &&
    !plan.groups.some((v) => v.more);
  if (!plan.groups.length)
    return (
      <div className="yk-muted">
        {t('没有可移交的工作', 'No eligible work')}
      </div>
    );
  return (
    <div className="yk-stack">
      <div className="yk-split">
        <span>{t('选择交接内容', 'Select work')}</span>
        <Button size="small" onClick={reload}>
          {t('刷新预览', 'Refresh')}
        </Button>
      </div>
      {plan.groups.map((v) => (
        <div key={v.kind}>
          <Checkbox
            checked={selected.includes(v.kind)}
            disabled={busy || !!v.blocked}
            onChange={(e) => {
              pick(
                e.target.checked
                  ? [...selected, v.kind]
                  : selected.filter((k) => k !== v.kind)
              );
              check(false);
            }}
          >
            {category(lang, v.kind)} · {v.count}
            {v.more ? ' ' + t('本批完成后还可继续交接', 'More remaining') : ''}
          </Checkbox>
          {v.kind === 'files' && (
            <div className="yk-muted">
              {t(
                '仅移交个人根目录无引用、无版本且无重名的私有文件。请先撤销有效或待生效的授权。',
                'Only private root files without references, versions or conflicts. Revoke active and scheduled grants first.'
              )}
            </div>
          )}
          {v.blocked && <div className="yk-muted">{v.blocked}</div>}
        </div>
      ))}
      <Input.TextArea
        placeholder={t('交接原因', 'Handover reason')}
        maxLength={60}
        autoSize={{ minRows: 2 }}
        value={reason}
        onChange={(e) => note(e.target.value)}
      />
      {complete && (
        <Checkbox checked={disable} onChange={(e) => check(e.target.checked)}>
          {t(
            '交接后停用原账号并退出登录',
            'Disable and sign out the source account'
          )}
        </Checkbox>
      )}
      <div className="yk-muted">
        {t(
          '只移交所选工作，原账号的角色、权限和审批待办不随之转移。',
          'Roles, access grants and pending approvals stay with the original account.'
        )}
      </div>
      <div>
        <Popconfirm
          title={plan.sourceName + ' → ' + plan.targetName}
          description={
            disable
              ? t(
                  '将移交工作并停用原账号。',
                  'Transfer work and disable the account?'
                )
              : t('确认移交所选工作？', 'Transfer selected work?')
          }
          okText={t('确认交接', 'Transfer')}
          onConfirm={() => save(selected, complete && disable, reason.trim())}
        >
          <Button
            type="primary"
            loading={busy}
            disabled={!selected.length || !reason.trim()}
          >
            {t('确认交接', 'Transfer')}
          </Button>
        </Popconfirm>
      </div>
    </div>
  );
}
