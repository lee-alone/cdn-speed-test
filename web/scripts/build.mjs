// 前端构建入口：产物输出到 cloudflare-speedtest-go/static，供 Go 的 go:embed 打包。
// static/ 不入库，全新克隆需先执行一次 `npm run build`（或 `make web`）。
import { rm, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const webDir = dirname(dirname(fileURLToPath(import.meta.url)));
const staticDir = resolve(webDir, '../cloudflare-speedtest-go/static');

// 先清空旧产物，避免上一轮带哈希的文件残留。
await rm(staticDir, { recursive: true, force: true });

await build({
    root: webDir,
    configFile: resolve(webDir, 'vite.config.ts'),
    logLevel: 'info',
});

// go:embed 要求目录里至少有一个可嵌入的文件；构建成功时必然有 index.html，
// 这里再放一个占位文件，保证目录始终存在。
await writeFile(resolve(staticDir, '.gitkeep'), '');
