import {
  App,
  Button,
  ConfigProvider,
  Drawer,
  Dropdown,
  Result,
  Spin,
  Tag,
} from 'antd';
import zhCN from 'antd/locale/zh_CN';
import enUS from 'antd/locale/en_US';
import {
  DatabaseOutlined,
  ApartmentOutlined,
  AuditOutlined,
  ClockCircleOutlined,
  CodeOutlined,
  DownOutlined,
  FileTextOutlined,
  FolderOpenOutlined,
  HistoryOutlined,
  MenuOutlined,
  MonitorOutlined,
  OrderedListOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
  TeamOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { APIError, Client } from '../../sdk/typescript/src';
import type { Menu, Session } from '../../sdk/typescript/src';
import { SignIn, Profile } from './Account';
import { Navigation, menuTree } from './system/Navigation';
import { SystemPage, systemKey } from './system';
import type { Lang } from './system';
import { describe, tr, useAction } from './system/shared';
import { Generated } from './Generated';
import './styles.css';

const icons: Record<string, ReactNode> = {
  kit_access: <TeamOutlined />,
  kit_resources: <DatabaseOutlined />,
  kit_ops: <MonitorOutlined />,
  users: <TeamOutlined />,
  roles: <SafetyCertificateOutlined />,
  menus: <OrderedListOutlined />,
  units: <ApartmentOutlined />,
  dictionary: <FileTextOutlined />,
  settings: <SettingOutlined />,
  files: <FolderOpenOutlined />,
  audit: <AuditOutlined />,
  logins: <HistoryOutlined />,
  monitor: <MonitorOutlined />,
  tasks: <ClockCircleOutlined />,
  generator: <CodeOutlined />,
};

const title = (row: Menu, lang: Lang) =>
  (lang === 'en-US' && row.titleEn) || row.title;
const route = () => location.hash.slice(1);
function Site({ lang, toggle }: { lang: Lang; toggle(): void }) {
  const t = tr(lang);
  const [session, setSession] = useState<Session>();
  const [boot, setBoot] = useState(true);
  const [problem, setProblem] = useState('');
  const [local, mode] = useState(false);
  const [path, move] = useState(route);
  const [drawer, open] = useState(false);
  const [profile, edit] = useState(false);
  const { run, busy } = useAction(lang);
  const [client] = useState(
    () =>
      new Client(location.origin, async (url, init) => {
        const res = await fetch(url, init);
        if (res.status === 401) {
          setSession(undefined);
          edit(false);
          open(false);
        }
        return res;
      }),
  );
  const reload = useCallback(async () => {
    try {
      setSession(await client.session());
    } catch (e) {
      if (e instanceof APIError && e.status === 401) setSession(undefined);
      else throw e;
    }
  }, [client]);
  const load = useCallback(async () => {
    setBoot(true);
    setProblem('');
    try {
      mode((await client.health()).local);
      await reload();
    } catch (e) {
      setProblem(describe(e, lang));
    } finally {
      setBoot(false);
    }
  }, [lang, client, reload]);
  useEffect(() => {
    void load();
  }, [load]);
  const id = session?.user.id;
  useEffect(() => {
    if (!id) return;
    const update = () => {
      if (!document.hidden) void reload().catch(() => undefined);
    };
    const timer = setInterval(update, 45000);
    addEventListener('focus', update);
    return () => {
      clearInterval(timer);
      removeEventListener('focus', update);
    };
  }, [id, reload]);
  useEffect(() => {
    const update = () => {
      move(route());
      open(false);
      window.scrollTo(0, 0);
    };
    addEventListener('hashchange', update);
    return () => removeEventListener('hashchange', update);
  }, []);
  const items = session?.menus || [];
  const pages = items.filter((item) => item.component);
  const current = path ? pages.find((v) => v.path === path) : pages[0];
  const heading = current
    ? title(current, lang)
    : t('管理后台', 'Administration');
  useEffect(() => {
    document.title = (session ? heading : t('登录', 'Sign in')) + ' · YiSurKit';
    document.documentElement.lang = lang;
  }, [heading, session, lang]);
  const can = (p: string) =>
    p === 'session' || !!session?.role.permissions.includes(p);
  const links = (
    <Navigation
      tree={menuTree(items)}
      label={t('系统菜单', 'Navigation')}
      lang={lang}
      current={current?.key}
      icon={(m) =>
        Object.hasOwn(icons, m.key) ? (
          icons[m.key]
        ) : m.component ? (
          <FileTextOutlined />
        ) : null
      }
      onSelect={() => open(false)}
    />
  );
  const prefix = (
    <div className="kit-wordmark">
      <span aria-hidden="true">
        <CodeOutlined />
      </span>
      YiSurKit
    </div>
  );
  const language = (
    <Button type="text" onClick={toggle}>
      {t('English', '简体中文')}
    </Button>
  );
  if (boot)
    return (
      <div className="kit-center">
        <Spin size="large" />
      </div>
    );
  if (problem)
    return (
      <Result
        status="error"
        title={problem}
        extra={
          <Button onClick={() => void load()}>{t('重试', 'Retry')}</Button>
        }
      />
    );
  if (!session)
    return (
      <div className="kit-welcome">
        <div className="kit-welcome-top">
          {prefix}
          {language}
        </div>
        <SignIn
          client={client}
          lang={lang}
          local={local}
          onLogin={(s) => {
            location.hash = '';
            move('');
            setSession(s);
          }}
        />
      </div>
    );
  return (
    <div className="kit-shell">
      <header>
        <Button
          className="kit-menu-button"
          type="text"
          icon={<MenuOutlined />}
          aria-label={t('打开菜单', 'Open menu')}
          onClick={() => open(true)}
        />
        {prefix}
        <span className="kit-divider" />
        <span className="kit-product">{t('系统管理', 'Administration')}</span>
        <div className="kit-end">
          {local && <Tag>{t('测试环境', 'Test environment')}</Tag>}
          {language}
          <Dropdown
            trigger={['click']}
            menu={{
              items: [
                {
                  key: 'profile',
                  label: t('个人中心', 'My profile'),
                  onClick: () => edit(true),
                },
                {
                  key: 'logout',
                  label: t('退出登录', 'Sign out'),
                  disabled: busy,
                  onClick: () =>
                    void run(async () => {
                      await client.logout();
                      setSession(undefined);
                      location.hash = '';
                      move('');
                    }),
                },
              ],
            }}
          >
            <Button
              type="text"
              aria-label={t('账号菜单', 'Account menu')}
              icon={<UserOutlined />}
            >
              <span className="kit-person">{session.user.name}</span>
              <DownOutlined />
            </Button>
          </Dropdown>
        </div>
      </header>
      <aside>{links}</aside>
      <Drawer
        title="YiSurKit"
        open={drawer}
        placement="left"
        size={256}
        onClose={() => open(false)}
      >
        {links}
      </Drawer>
      <main>
        <h1>{heading}</h1>
        {!current ? (
          <Result
            status={pages.length ? '403' : 'info'}
            title={
              pages.length
                ? t('该页面不可用', 'Page unavailable')
                : t('当前账号暂无可用菜单', 'No pages available')
            }
            extra={
              pages.length ? (
                <a href={'#' + pages[0].path}>
                  {t('打开可用页面', 'Open first available page')}
                </a>
              ) : null
            }
          />
        ) : systemKey(current.component) ? (
          <SystemPage
            page={current.component}
            client={client}
            lang={lang}
            can={can}
            userId={session.user.id}
            onMenusChanged={() => void run(reload)}
            onModuleApplied={local && session.owner ? async (page) => {
              await reload();
              location.hash = page;
            } : undefined}
          />
        ) : (
          <Generated
            component={current.component}
            local={local}
            session={session}
            lang={lang}
          />
        )}
      </main>
      {profile && (
        <Profile
          client={client}
          lang={lang}
          session={session}
          close={() => edit(false)}
          reload={reload}
        />
      )}
    </div>
  );
}
function Root() {
  const [lang, change] = useState<Lang>(() =>
    localStorage.getItem('kit.language') === 'en-US' ? 'en-US' : 'zh-CN',
  );
  const toggle = () => {
    const next = lang === 'en-US' ? 'zh-CN' : 'en-US';
    localStorage.setItem('kit.language', next);
    change(next);
  };
  return (
    <ConfigProvider
      locale={lang === 'zh-CN' ? zhCN : enUS}
      button={{ autoInsertSpace: false }}
      theme={{
        token: {
          colorPrimary: '#0052d9',
          colorLink: '#0052d9',
          borderRadius: 3,
          borderRadiusLG: 3,
          borderRadiusSM: 2,
          colorBorder: '#d4d9e1',
          fontWeightStrong: 400,
          boxShadow: 'none',
          boxShadowSecondary: 'none',
          boxShadowTertiary: 'none',
          motion: false,
        },
        components: {
          Table: {
            headerBg: '#f5f7fa',
            headerColor: '#3d485c',
            cellPaddingBlockMD: 12,
          },
        },
      }}
    >
      <App>
        <Site lang={lang} toggle={toggle} />
      </App>
    </ConfigProvider>
  );
}
createRoot(document.getElementById('root')!).render(<Root />);
