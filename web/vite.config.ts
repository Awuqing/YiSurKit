import { defineConfig } from 'vite';

export default defineConfig({
  build: {
    rollupOptions: {
      onwarn(warning, warn) {
        // Ant Design 的客户端指令用于 RSC，在纯浏览器构建中没有运行时含义。
        if (
          warning.code === 'MODULE_LEVEL_DIRECTIVE' &&
          warning.message.includes('use client')
        )
          return;
        warn(warning);
      },
      output: {
        onlyExplicitManualChunks: true,
        manualChunks(id) {
          // 固定运行时、基础样式与表单依赖，表格和日期组件随页面加载。
          if (
            /node_modules\/(?:@ant-design\/(?:cssinjs|cssinjs-utils|fast-color|colors)|@rc-component\/(?:form|async-validator|util|motion)|@emotion\/[^/]+)\//.test(
              id
            )
          )
            return 'design';
          if (id.includes('/sdk/typescript/src/')) return 'sdk';
          if (/node_modules\/(react|react-dom|scheduler)\//.test(id))
            return 'react';
        },
      },
    },
  },
});
