// 验收服务只读取用例显式提供的框架配置。避免继承宿主的模块选择、数据库、支付或通知配置。
export function testEnvironment(): NodeJS.ProcessEnv {
  const env = { ...process.env };
  for (const name of Object.keys(env)) {
    if (name.toUpperCase().startsWith('YISURKIT_')) delete env[name];
  }
  return env;
}
