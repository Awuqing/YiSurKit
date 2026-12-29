import { Alert, ConfigProvider, theme } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import enUS from 'antd/locale/en_US';
import type { CSSProperties } from 'react';
import type { Client } from '../../../sdk/typescript/src';
import { Configs } from './Configs';
import { Files } from './Files';
import { Logins, Monitor } from './Observability';
import { Tasks } from './Tasks';
import type { Text } from './shared';
import './resources.css';

const permission = {
  dictionary: 'settings.read',
  settings: 'settings.read',
  files: 'files',
  monitor: 'monitor.read',
  tasks: 'tasks',
  logins: 'audit.read',
} as const;

export interface ResourcesProps {
  configTools?: import('../system/shared').Common['configTools'];
  client: Client;
  page: keyof typeof permission;
  lang: 'zh-CN' | 'en-US';
  can(permission: string): boolean;
}

const zh: Text = (value) => value;
const en: Text = (_, value) => value;

export function Resources({ client, page, lang, can, configTools }: ResourcesProps) {
  const { token } = theme.useToken();
  const text = lang === 'zh-CN' ? zh : en;
  if (!can(permission[page])) return <Alert type="warning" title={text('无访问权限', 'Access denied.')} />;
  const props = { client, text };
  const style = {
    '--yk-divider': token.colorBorderSecondary,
    '--yk-secondary': token.colorTextSecondary,
    '--yk-surface': token.colorBgContainer,
    color: token.colorText,
  } as CSSProperties;
  return (
    <ConfigProvider
      locale={lang === 'zh-CN' ? zhCN : enUS}
      theme={{
        token: {
          borderRadius: 2,
          borderRadiusLG: 2,
          fontWeightStrong: 400,
          boxShadow: 'none',
          boxShadowSecondary: 'none',
          boxShadowTertiary: 'none',
        },
      }}
    >
      <div key={page} className="yk-resources" style={style}>
        {(page === 'dictionary' || page === 'settings') && (
          <Configs {...props} tools={configTools} dictionary={page === 'dictionary'} writable={can('settings.write')} />
        )}
        {page === 'files' && <Files {...props} />}
        {page === 'monitor' && <Monitor {...props} />}
        {page === 'tasks' && <Tasks {...props} />}
        {page === 'logins' && <Logins {...props} />}
      </div>
    </ConfigProvider>
  );
}
