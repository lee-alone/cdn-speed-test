import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// 产物输出到 cloudflare-speedtest-go/static，供 Go 的 go:embed 打包进单文件二进制。
// static/ 不入库，make web（或 npm run build）生成。
export default defineConfig({
    plugins: [react()],
    build: {
        outDir: '../cloudflare-speedtest-go/static',
        emptyOutDir: true,
        assetsInlineLimit: 0,
    },
    server: {
        proxy: {
            '/api': {
                target: 'http://localhost:8080',
                changeOrigin: true,
            },
        },
    },
    test: {
        environment: 'node',
        include: ['src/**/*.test.ts'],
    },
});
