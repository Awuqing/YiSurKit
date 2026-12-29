// 将可嵌入的组件与 SDK 放入宿主编译目录，统一从宿主解析 React 和组件库。
// 不包含登录页、应用入口、测试、数据、生成器输出及服务端源码。
const fs = require('node:fs');
const path = require('node:path');

module.exports = function embed(destination) {
  const kit = path.resolve(__dirname, '..');
  const target = path.resolve(destination);
  for (const folder of [
    'web/src/system',
    'web/src/generator',
    'web/src/resources',
    'sdk/typescript/src',
  ]) {
    const src = path.join(kit, folder);
    const out = path.join(target, folder);
    fs.mkdirSync(out, { recursive: true });
    for (const file of fs.readdirSync(src, { withFileTypes: true })) {
      if (!file.isFile() || !/^[\w-]+\.(?:tsx?|css)$/.test(file.name)) continue;
      let value = fs.readFileSync(path.join(src, file.name), 'utf8');
      // SDK 单独发布为原生 ESM，源文件交给宿主构建时让打包器解析 .ts。
      if (folder === 'sdk/typescript/src') {
        value = value.replace(/(from ['"]\.\/[\w-]+)\.js(['"])/g, '$1$2');
      }
      const dest = path.join(out, file.name);
      if (!fs.existsSync(dest) || fs.readFileSync(dest, 'utf8') !== value) {
        fs.writeFileSync(dest, value);
      }
    }
  }
};
