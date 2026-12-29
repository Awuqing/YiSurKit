package platform

import (
	"github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"reflect"
)

type Operation struct {
	Name, Method, Path, Permission, Summary string
	Input, Output                           reflect.Type
	Idempotent                              bool
}
type route struct {
	Operation
	call func(*request) (any, error)
}

func endpoint[I, O any](name, method, path, permission, summary string, fn func(*request, I) (O, error)) route {
	return route{Operation: Operation{Name: name, Method: method, Path: "/v1" + path, Permission: permission, Summary: summary, Input: reflect.TypeFor[I](), Output: reflect.TypeFor[O]()}, call: func(c *request) (any, error) {
		var in I
		if err := c.read(&in); err != nil {
			return nil, err
		}
		return fn(c, in)
	}}
}
func once(r route) route { r.Idempotent = true; return r }
func baseRoutes() []route {
	return []route{
		endpoint[protocol.Empty, protocol.Health]("Health", "GET", "/health", "public", "健康检查", handleHealth),
		endpoint[protocol.ChallengeRequest, protocol.Challenge]("Challenge", "POST", "/auth/sms", "public", "发送短信验证码", handleChallenge),
		endpoint[protocol.LoginRequest, protocol.Session]("Login", "POST", "/auth/sessions", "public", "短信登录", handleLogin),
		endpoint[protocol.AccountCredentials, protocol.Session]("AccountLogin", "POST", "/auth/accounts", "public", "账号密码登录", handleAccountLogin),
		endpoint[protocol.AccountCredentials, protocol.User]("SetAccount", "PUT", "/session/account", "session", "短信登录后设置账号和密码", handleSetAccount),
		endpoint[protocol.Empty, protocol.Session]("Session", "GET", "/session", "session", "当前会话与菜单", handleSession),
		endpoint[protocol.Empty, protocol.Empty]("Logout", "DELETE", "/session", "session", "退出登录", handleLogout),
		endpoint[protocol.UsersQuery, protocol.Users]("Users", "GET", "/users", "users.read", "查看可见账号", handleUsers),
		once(endpoint[protocol.NewUser, protocol.User]("CreateUser", "POST", "/users", "owner", "创建账号", handleCreateUser)),
		endpoint("CloseAccount", "POST", "/users/{id}/close", "owner", "注销已停用且已完成工作交接的账号", closeAccount),
		endpoint[protocol.AccessChange, protocol.User]("ChangeAccess", "PUT", "/users/{id}/access", "owner", "变更账号权限", handleChangeAccess),
		endpoint[protocol.Page, protocol.Roles]("Roles", "GET", "/roles", "owner", "角色与数据范围", handleRoles),
		endpoint[protocol.RoleChange, protocol.Role]("ChangeRole", "PUT", "/roles/{key}", "owner", "保存角色", handleChangeRole),
		endpoint("Permissions", "GET", "/permissions", "owner", "可分配权限与内置角色", handlePermissions),
		endpoint("DeleteRole", "DELETE", "/roles/{key}", "owner", "删除未使用的自定义角色", handleDeleteRole),
		endpoint("Units", "GET", "/units", "units.read", "部门树", handleUnits),
		endpoint("SaveUnit", "PUT", "/units/{key}", "units.write", "新建或修改部门", handleSaveUnit),
		endpoint("DeleteUnit", "DELETE", "/units/{key}", "units.write", "删除空部门", handleDeleteUnit),
		endpoint("Menus", "GET", "/menus", "owner", "菜单树和已注册的页面", handleMenus),
		endpoint("SaveMenu", "PUT", "/menus/{key}", "owner", "新建或调整菜单和动态路由", handleSaveMenu),
		endpoint("DeleteMenu", "DELETE", "/menus/{key}", "owner", "删除自定义菜单", handleDeleteMenu),
		endpoint("Monitor", "GET", "/monitor", "monitor.read", "进程、API、存储和缓存运行状态", handleMonitor),
		endpoint("Logins", "GET", "/logins", "audit.read", "登录记录", handleLogins),
		endpoint("Templates", "GET", "/generator/templates", "generator", "可导入的表结构", handleTemplates),
		endpoint("ScaffoldPlugin", "POST", "/development/plugins", "owner", "预览或创建本机项目插件", scaffoldPlugin),
		endpoint("StartupModules", "GET", "/development/modules", "owner", "查看本机开发项目的启动模块", startupModules),
		endpoint("SetStartupModules", "PUT", "/development/modules", "owner", "保存本机开发项目的默认模块", setStartupModules),
		endpoint("GeneratorWorkspace", "GET", "/generator/workspace", "owner", "查看本机项目的数据表和接入选项", handleGeneratorWorkspace),
		endpoint("ApplyModule", "POST", "/generator/apply", "owner", "生成代码并接入本机项目", handleApplyModule),
		endpoint("Preview", "POST", "/generator/preview", "generator", "预览生成代码", handlePreview),
		endpoint("Archive", "POST", "/generator/archive", "generator", "导出代码压缩包", handleArchive),
		endpoint("Avatar", "GET", "/session/avatar", "session", "获取自己的头像", readAvatar),
		endpoint("SaveAvatar", "PUT", "/session/avatar", "session", "更新或清除自己的头像", saveAvatar),
		endpoint("Profile", "PUT", "/session/profile", "session", "修改个人资料", handleProfile),
		endpoint("DeleteConfig", "DELETE", "/configs/{kind}/{key}", "settings.write", "删除参数或字典", handleDeleteConfig),
		endpoint[protocol.ConfigQuery, protocol.Configs]("Configs", "GET", "/configs", "settings.read", "查看设置参数和字典", handleConfigs),
		endpoint[protocol.ConfigChange, protocol.Config]("SaveConfig", "PUT", "/configs/{kind}/{key}", "settings.write", "保存设置参数或字典", handleSaveConfig),
		endpoint[protocol.AuditQuery, protocol.Audits]("Audit", "GET", "/audit", "audit.read", "查看操作审计", handleAudit),
		endpoint[protocol.FileQuery, protocol.Files]("Files", "GET", "/files", "files", "查看可见文件", handleFiles),
		endpoint[protocol.Upload, protocol.File]("Upload", "POST", "/files", "files", "上传私有文件", handleUpload),
		endpoint[protocol.Empty, protocol.Download]("Download", "GET", "/files/{id}", "files", "下载私有文件", handleDownload),
		endpoint[protocol.Empty, protocol.Empty]("DeleteFile", "DELETE", "/files/{id}", "files", "移除私有文件", handleDeleteFile),
		endpoint[protocol.Page, protocol.Tasks]("Tasks", "GET", "/tasks", "tasks", "定时任务列表", handleTasks),
		endpoint[protocol.TaskChange, protocol.Task]("ConfigureTask", "PUT", "/tasks/{key}", "tasks", "设置任务周期", handleConfigureTask),
		endpoint[protocol.Revision, protocol.Task]("Schedule", "POST", "/tasks/{key}/schedule", "tasks", "请求提前执行", handleSchedule),
		endpoint[protocol.Page, protocol.Runs]("Runs", "GET", "/runs", "tasks", "查看执行记录", handleRuns),
	}
}
func Operations() []Operation {
	var ops []Operation
	for _, v := range routes() {
		ops = append(ops, v.Operation)
	}
	return ops
}
