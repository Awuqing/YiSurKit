import { Alert, App, Button } from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import { APIError } from '../../../sdk/typescript/src';
import { formatDate } from './region';

export type Lang = 'zh-CN' | 'en-US';
export const tr = (lang: Lang) => (zh: string, en: string) =>
  lang === 'zh-CN' ? zh : en;
export function date(seconds: number, lang: Lang) {
  return formatDate(seconds, lang);
}
const fieldHints: Record<string, string> = {
  'account/password': 'Check your username and password.',
  challenge: 'Check the phone number and six-digit code.',
  config: 'Check the name and value.',
  'createdFrom/createdTo': 'Choose an end time after the start time.',
  dictionary: 'Check the options and remove duplicate values.',
  file: 'Check the file name and size.',
  intervalSeconds: 'Check the run interval.',
  menu: 'Check the menu name and order.',
  parent: 'Choose an active parent within the 16-level limit.',
  'parent/component': 'Choose a folder for the page.',
  path: 'A folder does not need a page URL.',
  'permissions/scope': 'Check the permissions and data scope.',
  profile: 'Check your name and email.',
  protected_route: 'This menu cannot be moved or disabled.',
  role: 'Check the role name and data scope.',
  'role/unit': 'Select an available role and department.',
  route: 'Check the selected page and URL.',
  unit: 'Check the department name and parent department.',
  user: 'Check the name, mobile number and email.',
  phone: 'Enter a valid mobile number.',
  query: 'Check the search filters.',
  parameter: 'Check the value.',
  pagination: 'Refresh and search again.',
};
export function describe(e: unknown, lang: Lang) {
  const t = tr(lang);
  if (e instanceof APIError) {
    const messages: Record<string, string> = {
      invalid_input: 'Check the information and try again.',
      duplicate_path:
        'This page URL is already in use. Choose a different one.',
      sms_unavailable: 'Unable to send the code. Try again later.',
      cache_unavailable: 'The service is temporarily unavailable.',
      internal: 'The service is temporarily unavailable.',
      file_referenced: 'This file is in use. Check its references first.',
      references_unavailable: 'References could not be checked. The file was kept.',
      plugin_exists: 'This plugin or its files already exist.',
      invalid_plugin: 'Check the plugin name and key.',
      invalid_modules: 'Check the available modules and their dependencies.',
      startup_changed: 'Reopen the module settings and check the project file.',
      project_changed: 'Project files changed. Review them before trying again.',
      revision_conflict: 'This record changed. Refresh and try again.',
      forbidden: 'Permission denied',
      unauthorized: 'Please sign in again',
      account_exists: 'This account already exists',
      account_closed: 'This account has been closed.',
      account_active: 'Disable this account first.',
      handover_required: 'Hand over ongoing work before closing the account.',
      endpoint_referenced: 'Another endpoint still uses this replacement.',
      role_in_use: 'This role is assigned to a user',
      unit_in_use: 'Remove members and subdepartments first',
      not_found: 'This record no longer exists',
      rate_limited: 'Please try again later',
      sms_required: 'Sign in with a new SMS code first',
    };
    const { field, code, message } = e.problem;
    if (code === 'invalid_input' && field && Object.hasOwn(fieldHints, field))
      return t(message, fieldHints[field]);
    return t(
      message || '操作失败，请重试',
      Object.hasOwn(messages, code)
        ? messages[code]
        : 'Unable to complete the request. Try again.',
    );
  }
  return t('服务连接失败，请重试', 'Unable to connect. Try again.');
}

// 卸载或切换页码时忽略迟到的返回。权限或筛选变动时不再展示旧页内容。
export function useLoad<T>(fn: () => Promise<T>, key: string, lang: Lang) {
  const current = useRef(fn);
  current.current = fn;
  const [index, setIndex] = useState(0);
  const [result, setResult] = useState<{
    key: string;
    data?: T;
    error?: string;
  }>();
  const request = JSON.stringify([key, index]);
  const reload = useCallback(() => setIndex((i) => i + 1), []);
  useEffect(() => {
    let active = true;
    current.current().then(
      (data) => {
        if (active) setResult({ key: request, data });
      },
      (error) => {
        if (active) setResult({ key: request, error: describe(error, lang) });
      },
    );
    return () => {
      active = false;
    };
  }, [request, lang]);
  const settled = result?.key === request;
  return {
    data: settled ? result.data : undefined,
    error: settled ? result.error : undefined,
    loading: !settled,
    reload,
  };
}
export function useAction(lang: Lang) {
  const { message } = App.useApp();
  const pending = useRef(false);
  const [busy, set] = useState(false);
  const run = async (action: () => Promise<void>, success?: string) => {
    if (pending.current) return;
    pending.current = true;
    set(true);
    try {
      await action();
      if (success)
        message.success({ content: success, key: 'kit-saved', duration: 1.6 });
    } catch (error) {
      message.error({
        content: describe(error, lang),
        key: 'kit-action-error',
      });
    } finally {
      pending.current = false;
      set(false);
    }
  };
  return { busy, run };
}
export function LoadError({
  request,
  lang,
}: {
  request: { error?: string; reload(): void };
  lang: Lang;
}) {
  return request.error ? (
    <Alert
      showIcon
      type="error"
      title={request.error}
      action={
        <Button size="small" onClick={request.reload}>
          {tr(lang)('重试', 'Retry')}
        </Button>
      }
    />
  ) : null;
}
