# 通用资源页面

宿主提供登录后的 SDK 客户端、菜单组件代号、语言和当前会话的权限判断函数。组件内部不创建会话，不保存文件和表单草稿。页面标题、导航和权限变更后的会话刷新由宿主负责。

```tsx
import { Resources, type ResourcesProps } from './resources';
import type { Client, Session } from '../../sdk/typescript/src';

export function ResourcePage({ client, session, page, lang }: {
  client: Client;
  session: Session;
  page: ResourcesProps['page'];
  lang: ResourcesProps['lang'];
}) {
  return <Resources client={client} page={page} lang={lang}
    can={(key) => session.role.permissions.includes(key)} />;
}
```

| page | 权限 | 能力 |
| --- | --- | --- |
| `dictionary` | `settings.read`，写入需 `settings.write` | 按标识查找字典，分页维护字典项 |
| `settings` | `settings.read`，写入需 `settings.write` | 管理参数和设置，保留文本、数字、布尔值和结构化 JSON 类型 |
| `files` | `files` | 按名称、所有者筛选，上传非空且不超过 4 MiB 的文件，按每行的 `canDelete` 决定是否显示删除 |
| `monitor` | `monitor.read` | 阅读进程、数据库、缓存及最近五分钟 API 统计，可选每 30 秒刷新 |
| `tasks` | `tasks` | 设置 5 秒至 30 天的周期，启停任务，确认提前调度，查看执行状态、处理数和错误码 |
| `logins` | `audit.read` | 按用户 ID、请求 ID 和本地自然日范围筛选，结束日计入范围 |

列表在服务端分页。修改和删除配置、变更任务和请求提前执行都会提交当前版本。文件下载按二进制保存。操作失败时保留原输入，发生版本冲突后可关闭编辑、刷新列表并核对新值。

## 浏览器验收

从已登录的中文管理员界面调用 `acceptance.mjs`。务必使用临时库和私有测试文件目录。函数会创建、编辑、删除本次生成的测试数据，校验文件内容。默认不会修改任务计划。可选 `taskKey` 只用于专门注册的本地测试任务，不能使用真实任务名。不要把测试代码导入产品入口。

```js
import { verifyResources } from '../src/resources/acceptance.mjs';

// openPage 用宿主自己的导航切换到对应组件，等待菜单弹层收起。
await verifyResources(page, openPage);
// 限定场景时可用第三参数，例如 { pages: ['files', 'monitor'] }。
```

在 `web` 目录执行 `npm run typecheck`、`npm run build` 和调用上述函数的宿主 Playwright 测试。
