import type { Common } from './shared';

type Labels = Record<string, [string, string]>;
const actions: Labels = {
  Login: ['短信登录', 'Sign in by SMS'],
  AccountLogin: ['账号登录', 'Sign in with password'],
  SetAccount: ['设置账号和密码', 'Set username and password'],
  Logout: ['退出登录', 'Sign out'],
  CreateUser: ['新建用户', 'Add user'],
  CloseAccount: ['注销账号', 'Close account'],
  RecycleArticle: ['回收文章', 'Move article to bin'],
  RestoreRecycled: ['恢复记录', 'Restore from bin'],
  PurgeRecycled: ['永久删除', 'Delete permanently'],
  ChangeAccess: ['修改用户权限', 'Change user access'],
  ChangeRole: ['保存角色', 'Save role'],
  DeleteRole: ['删除角色', 'Delete role'],
  SaveUnit: ['保存部门', 'Save department'],
  DeleteUnit: ['删除部门', 'Delete department'],
  SaveMenu: ['保存菜单', 'Save menu'],
  DeleteMenu: ['删除菜单', 'Delete menu'],
  Profile: ['修改个人资料', 'Edit profile'],
  SaveConfig: ['保存参数或字典', 'Save setting or dictionary'],
  DeleteConfig: ['删除参数或字典', 'Delete setting or dictionary'],
  Upload: ['上传文件', 'Upload file'],
  DeleteFile: ['删除文件', 'Delete file'],
  ConfigureTask: ['设置任务周期', 'Change task interval'],
  Schedule: ['安排任务执行', 'Schedule task'],
  Archive: ['导出代码', 'Export code'],
  ApplyModule: ['生成并接入模块', 'Generate and connect module'],
  'sso.login': ['登录', 'Sign in'],
  'sso.revoke': ['退出登录', 'Sign out'],
};
const permissions: Labels = {
  owner: ['主管理员', 'Owner'],
  session: ['已登录用户', 'Signed-in users'],
  'users.read': ['查看用户', 'View users'],
  'units.read': ['查看部门', 'View departments'],
  'units.write': ['管理部门', 'Manage departments'],
  'settings.read': ['查看参数和字典', 'View settings and dictionaries'],
  'settings.write': ['维护参数和字典', 'Edit settings and dictionaries'],
  'audit.read': ['查看日志', 'View logs'],
  'monitor.read': ['查看运行状态', 'View system status'],
  tasks: ['管理任务', 'Manage tasks'],
  files: ['使用文件管理', 'Manage files'],
  generator: ['生成代码', 'Generate code'],
};

function label(
  c: Pick<Common, 'lang'>,
  key: string,
  defaults: Labels,
  extra?: Record<string, string>,
  name?: string,
) {
  if (extra && Object.hasOwn(extra, key)) return extra[key];
  if (c.lang === 'zh-CN' && name) return name;
  if (Object.hasOwn(defaults, key))
    return defaults[key][c.lang === 'en-US' ? 1 : 0];
  return name || key;
}
export function permissionName(c: Common, key: string, name?: string) {
  return label(c, key, permissions, c.permissionNames, name);
}
export function actionName(c: Pick<Common, 'lang' | 'auditNames'>, key: string) {
  return label(c, key, actions, c.auditNames);
}
