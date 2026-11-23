import { rmSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";

// 开发时把接口代理到 sprout web（默认 127.0.0.1:3939）；构建产物输出到 Go 侧嵌入的目录。
// changeOrigin 保持 false：后端按浏览器看到的 Host 校验，开发时在 webui.jsonc 的 allowOrigins 里放行 http://localhost:5173。
const backend = process.env.SPROUT_WEB ?? "http://127.0.0.1:3939";
const outDir = fileURLToPath(new URL("../internal/webui/dist", import.meta.url));

// 输出目录里有提交进仓库的 placeholder.html，不能整个清空；只清掉上一次的 assets，免得旧文件被一起嵌进程序。
function cleanAssets(): Plugin {
  return {
    name: "sprout-clean-assets",
    apply: "build",
    buildStart() {
      rmSync(`${outDir}/assets`, { recursive: true, force: true });
    },
  };
}

export default defineConfig({
  plugins: [react(), cleanAssets()],
  build: {
    outDir,
    emptyOutDir: false,
    assetsDir: "assets",
    chunkSizeWarningLimit: 800,
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": { target: backend, changeOrigin: false },
      "/auth": { target: backend, changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
  },
});
