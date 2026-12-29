import { useState } from 'react';
import { Button, Checkbox, Drawer, Spin, Typography } from 'antd';
import { ModuleHistory, NewPlugin } from './ModuleTools';
import type {
  ModuleOffer,
  Client,
  ModuleInfo,
  ModuleDefaults,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  tr,
  useLoad,
  useAction,
  LoadError,
  type Lang,
} from '../../system/feedback';

type ChoiceProps = { items: ModuleInfo[]; lang: Lang };

export default function ModuleConfig({
  items,
  lang,
  openStartup,
  client,
  offer,
}: ChoiceProps &
  Pick<FeatureProps, 'openStartup' | 'client'> & { offer?: ModuleOffer }) {
  const t = tr(lang);
  const [open, show] = useState(false);
  const [history, log] = useState(false);
  return (
    <>
      <div className="yk-toolbar">
        <Button onClick={openStartup ?? (() => show(true))}>
          {t('生成启动配置', 'Startup settings')}
        </Button>
        <Button onClick={() => log(true)}>
          {t('变更记录', 'Change history')}
        </Button>
        {offer && (
          <span className="yk-muted">
            {offer.product} · {offer.edition} · {offer.plan}
          </span>
        )}
      </div>
      {history && (
        <ModuleHistory
          client={client}
          lang={lang}
          items={items}
          close={() => log(false)}
        />
      )}
      {open && (
        <Drawer
          title={t('生成启动配置', 'Startup settings')}
          open
          onClose={() => show(false)}
          size={520}
        >
          <Choices items={items} lang={lang} />
        </Drawer>
      )}
    </>
  );
}

export function StartupModules({
  client,
  lang,
  close,
}: {
  client: Client;
  lang: Lang;
  close(): void;
}) {
  const t = tr(lang);
  const q = useLoad(() => client.startupModules(), 'startup', lang);
  const { run, busy } = useAction(lang);
  const defaults = q.data?.defaults;
  const [creating, add] = useState(false);
  const save = defaults
    ? (profile: string) =>
        void run(async () => {
          await client.setStartupModules({
            profile,
            fingerprint: defaults.fingerprint,
          });
          close();
        }, t('已保存，重新构建启动后生效', 'Saved. Rebuild and restart to apply.'))
    : undefined;
  return (
    <Drawer
      title={t('启动模块', 'Startup modules')}
      open
      onClose={busy ? undefined : close}
      size={520}
    >
      <LoadError request={q} lang={lang} />
      {q.loading && <Spin />}
      {q.data?.project && (
        <div className="yk-toolbar">
          <Button disabled={busy} onClick={() => add(true)}>
            {t('新建插件', 'Create plugin')}
          </Button>
        </div>
      )}
      {creating && (
        <NewPlugin client={client} lang={lang} close={() => add(false)} />
      )}
      {q.data?.offer && (
        <p>
          {q.data.offer.product} · {q.data.offer.edition} · {q.data.offer.plan}
        </p>
      )}
      {q.data && (
        <Choices
          items={q.data.items}
          lang={lang}
          active={q.data.active}
          defaults={defaults}
          invalid={q.data.project && !defaults}
          busy={busy}
          save={save}
        />
      )}
    </Drawer>
  );
}

function Choices({
  items,
  lang,
  active,
  defaults,
  invalid,
  save,
  busy,
}: ChoiceProps & {
  active?: string;
  defaults?: ModuleDefaults;
  invalid?: boolean;
  busy?: boolean;
  save?: (profile: string) => void;
}) {
  const t = tr(lang);
  const choices = items.filter((v) => v.key !== 'tenants');
  const enabled = choices.filter((v) => v.enabled).map((v) => v.key);
  const index = new Map(
    choices.filter((v) => !v.restricted).map((v) => [v.key, v])
  );
  const parse = (value?: string) =>
    value === 'all'
      ? null
      : value === 'core'
      ? []
      : value?.split(',') ?? enabled;
  // null 保留 all 的语义，手动逐项选择则只包含当前清单里的模块。
  const [selected, pick] = useState<string[] | null>(() =>
    parse(defaults?.profile ?? active)
  );
  const explicit = selected ?? [...index.keys()];
  const plan = new Set(explicit);
  for (const key of plan)
    for (const dep of index.get(key)?.dependencies ?? []) plan.add(dep);
  const profile =
    selected === null ? 'all' : [...plan].sort().join(',') || 'core';
  const added = [...plan]
    .filter((key) => !explicit.includes(key))
    .map((key) => {
      const item = index.get(key);
      return item ? t(item.name, item.key) : key;
    });
  return (
    <div className="yk-stack">
      <div className="yk-muted">
        {defaults
          ? t(
              '修改项目默认值，重新构建启动后生效。启动参数和环境变量优先。',
              'Rebuild and restart to apply. Flags and environment variables take precedence.'
            )
          : invalid
          ? t(
              '无法读取项目默认值，请检查 modules.txt。仍可复制启动配置。',
              'Check modules.txt. You can still copy the startup setting.'
            )
          : t(
              '基础后台始终保留。复制下方配置到启动环境，重启后生效。',
              'Core stays enabled. Copy the setting to the environment and restart.'
            )}
      </div>
      <div className="yk-toolbar">
        <Button size="small" onClick={() => pick([])}>
          {t('仅基础后台', 'Core only')}
        </Button>
        <Button size="small" onClick={() => pick(parse(active))}>
          {t('当前配置', 'Current')}
        </Button>
        {defaults && (
          <Button size="small" onClick={() => pick(parse(defaults.profile))}>
            {t('项目默认', 'Project default')}
          </Button>
        )}
        <Button size="small" onClick={() => pick(null)}>
          {t('全选', 'Select all')}
        </Button>
      </div>
      <div className="yk-choices">
        {choices.map((v) => (
          <Checkbox
            checked={plan.has(v.key)}
            disabled={
              !!v.restricted || (plan.has(v.key) && !explicit.includes(v.key))
            }
            key={v.key}
            onChange={(e) =>
              pick(
                e.target.checked
                  ? [...explicit, v.key]
                  : explicit.filter((k) => k !== v.key)
              )
            }
          >
            {t(v.name, v.key)}
            {v.restricted ? t('（未授权）', ' (unavailable)') : ''}
          </Checkbox>
        ))}
      </div>
      {added.length > 0 && (
        <div className="yk-muted">
          {t('已补齐所需模块', 'Added dependencies') + ' ' + added.join(' · ')}
        </div>
      )}
      {selected === null && (
        <div className="yk-muted">
          {t(
            '全选会启用授权范围内的所有模块。',
            'All available modules will be enabled.'
          )}
        </div>
      )}
      <Typography.Text copyable style={{ overflowWrap: 'anywhere' }}>
        {'YISURKIT_MODULES=' + profile}
      </Typography.Text>
      {save && (
        <div className="yk-toolbar">
          <Button
            type="primary"
            disabled={profile === defaults?.profile}
            loading={busy}
            onClick={() => save(profile)}
          >
            {t('保存为项目默认', 'Save as project default')}
          </Button>
        </div>
      )}
    </div>
  );
}
