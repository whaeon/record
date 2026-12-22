# frontend

观澜 Web 前端：React 19 + TypeScript + Vite + Tailwind CSS + shadcn/ui。

生产镜像由仓库根目录 `docker compose up` 构建（nginx 反代 `/api` 到 api 容器）。本地开发：

```bash
npm install
npm run dev
```

- 应用页面：`src/pages`，入口 `src/App.tsx`；未登录访问 `/` 渲染官网（`src/pages/Landing.tsx`），`/login` 渲染登录页。
- 公共滚动条样式：`public/scrollbars.css`；轨道透明、隐藏上下箭头。
- 公共静态资源：`public/robots.txt`、`public/manifest.webmanifest`、`public/og-cover.jpg`、`public/favicon.svg`。
- 设计系统与视觉风格约定见 `docs/DESIGN.md`；设计 tokens 实现在 `src/index.css`，官网、登录页与登录后工作台统一使用浅/深双主题科技视觉。

规格见仓库根目录 `docs/SPEC.md`，设计约定见 `docs/DESIGN.md`。
