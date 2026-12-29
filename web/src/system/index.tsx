import { Result, Spin } from 'antd';
import { lazy, Suspense, useCallback } from 'react';
import type { Common } from './shared';
import { tr } from './feedback';
import './system.css';

export type { Common, Lang } from './shared';
export { Client, APIError } from '../../../sdk/typescript/src';
export type { Menu, User } from '../../../sdk/typescript/src';

const Users = lazy(() =>
  import('./Accounts').then((v) => ({ default: v.Users })),
);
const Roles = lazy(() =>
  import('./Accounts').then((v) => ({ default: v.Roles })),
);
const Audit = lazy(() =>
  import('./Accounts').then((v) => ({ default: v.Audit })),
);
const Directory = lazy(() =>
  import('./Directory').then((v) => ({ default: v.Directory })),
);
const Generator = lazy(() =>
  import('../generator').then((v) => ({ default: v.Generator })),
);
const Resources = lazy(() =>
  import('../resources').then((v) => ({ default: v.Resources })),
);

export const pages = {
  users: 'users.read',
  roles: 'owner',
  menus: 'owner',
  units: 'units.read',
  dictionary: 'settings.read',
  settings: 'settings.read',
  files: 'files',
  audit: 'audit.read',
  logins: 'audit.read',
  monitor: 'monitor.read',
  tasks: 'tasks',
  generator: 'generator',
} as const;

export type SystemKey = keyof typeof pages;
export function systemKey(value: string): value is SystemKey {
  return Object.hasOwn(pages, value);
}
function View({ page, ...props }: Common & { page: SystemKey }) {
  const { client, lang } = props;
  const templates = useCallback(() => client.templates(), [client]);
  switch (page) {
    case 'users':
      return <Users {...props} />;
    case 'roles':
      return <Roles {...props} />;
    case 'audit':
      return <Audit {...props} />;
    case 'menus':
    case 'units':
      return <Directory {...props} page={page} />;
    case 'generator':
      return (
        <Generator
          lang={lang}
          templates={templates}
          project={props.onModuleApplied ? client : undefined}
          onApplied={props.onModuleApplied}
          preview={(v) => client.preview(v)}
          archive={(v) => client.archive(v)}
        />
      );
    default:
      return (
        <Resources client={client} lang={lang} page={page} can={props.can} configTools={props.configTools} />
      );
  }
}
export function SystemPage(props: Common & { page: string }) {
  const { page, can, lang } = props;
  if (!systemKey(page) || !can(pages[page]))
    return (
      <Result status="403" title={tr(lang)('没有访问权限', 'Access denied')} />
    );
  return (
    <div className="yk-page">
      <Suspense fallback={<Spin />}>
        <View key={page} {...props} page={page} />
      </Suspense>
    </div>
  );
}
