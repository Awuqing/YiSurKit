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
          if (/node_modules\/(?:@ant-design|@emotion)\//.test(id))
            return 'controls';
          if (/node_modules\/(react|react-dom|scheduler)\//.test(id))
            return 'react';
          if (/node_modules\/(@rc-component|rc-[^/]+)\//.test(id))
            return 'controls';
        },
      },
    },
  },
});
