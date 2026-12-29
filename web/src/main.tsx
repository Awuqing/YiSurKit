import {
  App,
  Alert,
  theme as antTheme,
  Button,
  ConfigProvider,
  Drawer,
  Dropdown,
  Result,
  Form,
  Input,
  Modal,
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
import { lazy, Suspense, useCallback, useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { APIError, Client } from '../../sdk/typescript/src';
import type { Menu, Session, Health } from '../../sdk/typescript/src';
import { SignIn, Profile } from './Account';
import { Navigation, menuTree } from './system/Navigation';
import { SystemPage, systemKey } from './system';
import type { Lang } from './system';
import { describe, tr, useAction } from './system/feedback';
import { Generated } from './Generated';
import { basePath } from './features/shared';
import { useDisplay, useDark, type Display } from './features/useDisplay';
import { PageStack } from './features/PageStack';
import { Feature } from './features';
import { InboxBell } from './features/InboxBell';
import './styles.css';

const StartupModules = lazy(() =>
  import('./features/gateway/Modules').then((v) => ({
    default: v.StartupModules,
  }))
);
const AvatarEditor = lazy(() => import('./features/AvatarEditor'));
const Personalize = lazy(() => import('./features/Personalize'));
const ConfigTools = lazy(() =>
  import('./features/controls/Versions').then((v) => ({
    default: v.ConfigTools,
  }))
);
const FederationPrompt = lazy(() =>
  import('./features/federation/Account').then((v) => ({
    default: v.FederationPrompt,
  }))
);

const icons: Record<string, ReactNode> = {
  kit_access: <TeamOutlined />,
  kit_resources: <DatabaseOutlined />,
  kit_ops: <MonitorOutlined />,
  kit_business: <FolderOpenOutlined />,
  kit_security: <SafetyCertificateOutlined />,
  tenants: <ApartmentOutlined />,
  payments: <OrderedListOutlined />,
  oxs: <DatabaseOutlined />,
  oxs_media: <FolderOpenOutlined />,
  federation: <SafetyCertificateOutlined />,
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
function Site({
  lang,
  toggle,
  display,
  apply,
}: {
  lang: Lang;
  toggle(): void;
  display: Display;
  apply: (v: Display) => void;
}) {
  const t = tr(lang);
  const [session, setSession] = useState<Session>();
  const [boot, setBoot] = useState(true);
  const [problem, setProblem] = useState('');
  const [health, setHealth] = useState<Health>();
  const local = !!health?.local;
  const multiple = health?.mode === 'platform' || health?.mode === 'tenant';
  const [switching, showSwitch] = useState(false);
  const site = display.site;
  const design =
    display.user === session?.user?.id ? display.features : undefined;
  const brand = health?.name || site?.brand.name || 'YiSurKit';
  const [customizing, customize] = useState(false);
  const [startup, setStartup] = useState(false);
  const openStartup =
    local && !multiple && !basePath && session?.owner
      ? () => setStartup(true)
      : undefined;
  useEffect(() => setStartup(false), [session?.user.id]);
  const [collapsed, collapse] = useState(false);
  useEffect(() => {
    collapse(!!design?.preferences.collapsed);
  }, [design?.preferences.collapsed, session?.user?.id]);
  useEffect(() => {
    const icon = site?.brand.favicon || site?.brand.logo;
    if (!icon) return;
    const el = document.createElement('link');
    el.rel = 'icon';
    el.href = icon;
    document.head.appendChild(el);
    return () => el.remove();
  }, [site?.brand.logo, site?.brand.favicon]);
  const [path, move] = useState(route);
  const [drawer, open] = useState(false);
  const [profile, edit] = useState(false);
  const { run, busy } = useAction(lang);
  const [client] = useState(
    () =>
      new Client(location.origin + basePath, async (url, init) => {
        const res = await fetch(url, init);
        if (res.status === 401) {
          setSession(undefined);
          edit(false);
          open(false);
        }
        return res;
      })
  );
  const reload = useCallback(async () => {
    try {
      const next = await client.session();
      // 聚焦、轮询和权限通知都可能返回同一份会话。保持菜单和权限的引用，
      // 避免生成模块重复加载字段定义，丢失未提交的表单和搜索条件。
      setSession((current) =>
        current && JSON.stringify(current) === JSON.stringify(next)
          ? current
          : next
      );
    } catch (e) {
      if (e instanceof APIError && e.status === 401) setSession(undefined);
      else throw e;
    }
  }, [client]);
  const load = useCallback(async () => {
    setBoot(true);
    setProblem('');
    try {
      setHealth(await client.health());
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
  const [photo, changePhoto] = useState<{ id: string; data: string }>();
  useEffect(() => {
    let active = true;
    if (id && !session?.maintenance)
      void client
        .avatar()
        .then((v) => {
          if (active) changePhoto({ id, data: v.data });
        })
        .catch(() => {
          if (active) changePhoto(undefined);
        });
    return () => {
      active = false;
    };
  }, [client, id, session?.maintenance]);
  useDisplay(
    client,
    !!health?.controls,
    session?.maintenance ? undefined : id,
    apply
  );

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
  const rules = design?.rules || [];
  const rule = (item: Menu) => rules.find((v) => v.key === item.key);
  const items = (session?.menus || []).map((item) => {
    const word = design?.words.find((w) => w.key === item.key);
    return word
      ? { ...item, title: word.chinese, titleEn: word.english }
      : item;
  });
  const pages = items.filter((item) => item.component && !rule(item)?.external);
  const inbox = pages.find(
    (v) => v.component === 'messages' && !rule(v)?.hidden
  );
  const [pathname, query] = path.split('?', 2);
  const current = pathname
    ? pages.find((v) => v.path === pathname)
    : pages.find(
        (v) => !rule(v)?.hidden && v.key === design?.preferences.homepage
      ) ?? pages.find((v) => !rule(v)?.hidden);
  const heading = current
    ? title(current, lang)
    : t('管理后台', 'Administration');
  useEffect(() => {
    document.title = (session ? heading : t('登录', 'Sign in')) + ' · ' + brand;
    document.documentElement.lang = lang;
  }, [heading, session, lang, brand]);
  const can = (p: string) =>
    p === 'session' || !!session?.role.permissions.includes(p);
  const links = (
    <Navigation
      tree={menuTree(items, (item) => !rule(item)?.hidden)}
      link={(item, attrs) => {
        const r = rule(item);
        if (r?.external)
          return (
            <a
              {...attrs}
              href={r.external}
              target="_blank"
              rel="noopener noreferrer"
            />
          );
        return (
          <a
            {...attrs}
            href={'#' + item.path + (r?.params ? '?' + r.params : '')}
          />
        );
      }}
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
      {site?.brand.logo ? (
        <img src={site.brand.logo} alt="" width="28" height="28" />
      ) : (
        <span aria-hidden="true">
          <CodeOutlined />
        </span>
      )}
      <div className="yk-ellipsis" title={brand}>
        {brand}
      </div>
    </div>
  );
  const language = (
    <Button type="text" onClick={toggle}>
      {t('English', '简体中文')}
    </Button>
  );
  const switchDialog = multiple && switching && (
    <Modal
      open
      title={t('切换工作区', 'Switch workspace')}
      onCancel={() => showSwitch(false)}
      footer={null}
      width={400}
    >
      <Form
        layout="vertical"
        onFinish={({ key }) => location.assign('/t/' + key + '/')}
      >
        <Form.Item
          name="key"
          label={t('租户标识', 'Tenant ID')}
          rules={[
            {
              required: true,
              pattern: /^[a-z][a-z0-9_]{1,39}$/,
              message: t(
                '输入 2 到 40 位小写字母、数字或下划线，以字母开头',
                'Use 2–40 lowercase letters, digits or underscores, starting with a letter'
              ),
            },
          ]}
        >
          <Input autoComplete="organization" maxLength={40} />
        </Form.Item>
        <div className="yk-split">
          {basePath ? (
            <a href="/">{t('返回平台', 'Back to platform')}</a>
          ) : (
            <span />
          )}
          <Button htmlType="submit" type="primary">
            {t('进入工作区', 'Open workspace')}
          </Button>
        </div>
      </Form>
    </Modal>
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
          <>
            <Button onClick={() => void load()}>{t('重试', 'Retry')}</Button>
            {basePath && (
              <Button href="/">{t('返回平台', 'Back to platform')}</Button>
            )}
          </>
        }
      />
    );
  if (!session)
    return (
      <div className="kit-welcome">
        <div className="kit-welcome-top">
          {prefix}
          <div className="yk-options">
            {multiple && (
              <Button type="text" onClick={() => showSwitch(true)}>
                {t('切换工作区', 'Switch workspace')}
              </Button>
            )}
            {language}
          </div>
          {switchDialog}
        </div>
        <div className="kit-entry">
          {site?.maintenance && (
            <Alert type="warning" title={site.maintenance} />
          )}
          {site?.brand.greeting && (
            <p className="kit-intro">{site.brand.greeting}</p>
          )}
          <SignIn
            federation={health?.federation}
            client={client}
            lang={lang}
            local={local}
            onLogin={(s) => {
              const destination = new URLSearchParams(location.search).has(
                'oxs_ticket'
              )
                ? s.menus.find((m) => m.component === 'oxs_media')?.path || ''
                : '';
              location.hash = destination;
              move(destination);
              setSession(s);
            }}
          />
        </div>
        {site?.brand.copyright && (
          <footer className="kit-foot">{site.brand.copyright}</footer>
        )}
      </div>
    );
  return (
    <div
      className={
        'kit-shell' +
        (collapsed ? ' kit-compact-nav' : '') +
        (design?.preferences.layout === 'wide' ? ' kit-centered' : '')
      }
    >
      {health?.federation && (
        <Suspense fallback={null}>
          <FederationPrompt client={client} session={session} lang={lang} />
        </Suspense>
      )}
      {switchDialog}
      <header>
        <Button
          className="kit-menu-button"
          type="text"
          icon={<MenuOutlined />}
          aria-label={t('打开菜单', 'Open menu')}
          onClick={() => {
            if (collapsed && innerWidth > 860) collapse(false);
            else open(true);
          }}
        />
        {prefix}
        <span className="kit-divider" />
        <span className="kit-product">{t('系统管理', 'Administration')}</span>
        <div className="kit-end">
          {local && <Tag>{t('测试环境', 'Test environment')}</Tag>}
          {!session.maintenance && (inbox || !basePath) && (
            <InboxBell
              key={session.user.id}
              path={inbox?.path}
              reload={reload}
              policyVersion={session.policyVersion}
              client={client}
              lang={lang}
            />
          )}
          {language}
          <Dropdown
            trigger={['click']}
            menu={{
              items: [
                ...(multiple
                  ? [
                      {
                        key: 'workspaces',
                        label: t('切换工作区', 'Switch workspace'),
                        onClick: () => showSwitch(true),
                      },
                    ]
                  : []),
                ...(openStartup
                  ? [
                      {
                        key: 'startup',
                        label: t('启动模块', 'Startup modules'),
                        onClick: openStartup,
                      },
                    ]
                  : []),
                ...(design
                  ? [
                      {
                        key: 'preferences',
                        label: t('界面偏好', 'Display preferences'),
                        onClick: () => customize(true),
                      },
                    ]
                  : []),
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
              icon={
                photo?.id === session.user.id && photo?.data ? (
                  <img
                    src={photo.data}
                    width={22}
                    height={22}
                    alt={t('我的头像', 'My avatar')}
                  />
                ) : (
                  <UserOutlined />
                )
              }
            >
              <span className="kit-person">{session.user.name}</span>
              <DownOutlined />
            </Button>
          </Dropdown>
        </div>
      </header>
      <aside>{links}</aside>
      <Drawer
        title={brand}
        open={drawer}
        placement="left"
        size={256}
        onClose={() => open(false)}
      >
        {links}
      </Drawer>
      <main>
        <h1>{heading}</h1>
        {session.maintenance ? (
          <Result
            status="info"
            title={t('系统维护中', 'Under maintenance')}
            subTitle={session.maintenance}
          />
        ) : !current ? (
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
        ) : (
          <PageStack
            key={JSON.stringify([
              session.user.id,
              session.role.key,
              session.role.permissions,
              !session.owner && session.policyVersion,
              design?.preferences.pageSize || 20,
              !!design?.preferences.tabs,
            ])}
            current={current}
            navigate={move}
            tabStore={
              design?.preferences.tabs
                ? 'kit.tabs.' + basePath + '.' + session.user.id
                : undefined
            }
            lang={lang}
            pages={pages}
            rules={rules}
            render={(item) =>
              systemKey(item.component) ? (
                <SystemPage
                  configTools={
                    design
                      ? (row, refresh) => (
                          <Suspense fallback={null}>
                            <ConfigTools
                              client={client}
                              row={row}
                              lang={lang}
                              can={can}
                              session={session}
                              refresh={refresh}
                            />
                          </Suspense>
                        )
                      : undefined
                  }
                  page={item.component}
                  client={client}
                  lang={lang}
                  can={can}
                  userId={session.user.id}
                  onMenusChanged={() => void run(reload)}
                  onModuleApplied={
                    local && !basePath && session.owner
                      ? async (page) => {
                          await reload();
                          location.hash = page;
                        }
                      : undefined
                  }
                />
              ) : !item.component.startsWith('generated.') ? (
                <Feature
                  params={
                    new URLSearchParams(
                      item.key === current.key && query !== undefined
                        ? query
                        : rule(item)?.params
                    )
                  }
                  features={design}
                  openStartup={openStartup}
                  page={item.component}
                  lang={lang}
                  client={client}
                  session={session}
                  reload={reload}
                  can={can}
                />
              ) : (
                <Generated
                  component={item.component}
                  local={local}
                  session={session}
                  lang={lang}
                />
              )
            }
          />
        )}
      </main>
      {startup && openStartup && (
        <Suspense fallback={<Spin fullscreen />}>
          <StartupModules
            client={client}
            lang={lang}
            close={() => setStartup(false)}
          />
        </Suspense>
      )}
      {customizing && design && (
        <Suspense fallback={<Spin fullscreen />}>
          <Personalize
            client={client}
            lang={lang}
            prefs={design.preferences}
            pages={pages.filter((item) => !rule(item)?.hidden)}
            close={() => customize(false)}
          />
        </Suspense>
      )}
      {profile && (
        <Profile
          federation={health?.federation}
          client={client}
          lang={lang}
          session={session}
          profileExtra={
            <Suspense fallback={null}>
              <AvatarEditor
                client={client}
                lang={lang}
                saved={(data) => changePhoto({ id: session.user.id, data })}
              />
            </Suspense>
          }
          close={() => edit(false)}
          reload={reload}
        />
      )}
    </div>
  );
}
function Root() {
  const [display, apply] = useState<Display>({});
  const pref = display.features?.preferences;
  const dark = useDark(pref?.mode);
  const primary = display.site?.brand.primary || '#0052d9';
  useEffect(() => {
    document.documentElement.dataset.appearance = dark ? 'dark' : 'light';
    document.documentElement.style.setProperty('--primary', primary);
  }, [dark, primary]);
  const [lang, change] = useState<Lang>(() =>
    localStorage.getItem('kit.language') === 'en-US' ? 'en-US' : 'zh-CN'
  );
  useEffect(() => {
    const fallback =
      localStorage.getItem('kit.language') ||
      pref?.language ||
      display.site?.brand.language;
    if (fallback) change(fallback === 'en-US' ? 'en-US' : 'zh-CN');
  }, [pref?.language, pref?.revision, display.site?.brand.language]);
  const toggle = () => {
    const next = lang === 'en-US' ? 'zh-CN' : 'en-US';
    localStorage.setItem('kit.language', next);
    change(next);
  };
  return (
    <ConfigProvider
      locale={lang === 'zh-CN' ? zhCN : enUS}
      button={{ autoInsertSpace: false }}
      componentSize={pref?.dense ? 'small' : 'middle'}
      theme={{
        algorithm: dark ? antTheme.darkAlgorithm : antTheme.defaultAlgorithm,
        token: {
          colorPrimary: primary,
          colorLink: dark ? '#86b1ff' : primary,
          borderRadius: 3,
          borderRadiusLG: 3,
          borderRadiusSM: 2,
          colorBorder: dark ? '#414858' : '#d4d9e1',
          fontWeightStrong: 400,
          boxShadow: 'none',
          boxShadowSecondary: 'none',
          boxShadowTertiary: 'none',
          motion: false,
        },
        components: {
          Table: {
            headerBg: dark ? '#242a35' : '#f5f7fa',
            headerColor: dark ? '#dadfe8' : '#3d485c',
            cellPaddingBlockMD: pref?.dense ? 6 : 12,
          },
        },
      }}
    >
      <App>
        <Site lang={lang} toggle={toggle} display={display} apply={apply} />
      </App>
    </ConfigProvider>
  );
}
createRoot(document.getElementById('root')!).render(<Root />);
