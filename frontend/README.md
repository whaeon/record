# frontend

交易复盘 Web 前端：React 19 + TypeScript + Vite + Tailwind CSS + shadcn/ui。

生产镜像由仓库根目录 `docker compose up` 构建（nginx 反代 `/api` 到 api 容器）。本地开发：

```bash
npm install
npm run dev
```

- 应用页面：`src/pages`，入口 `src/App.tsx`。
- 公共滚动条样式：`public/scrollbars.css`，应用与介绍页共用；轨道透明、隐藏上下箭头。
- 公共静态页：`public/intro.html`（项目介绍，SEO 可抓取）、`public/robots.txt`、`public/manifest.webmanifest`、`public/og-cover.jpg`。
- 应用本身在 `index.html` 标记 `noindex`；介绍页独立维护 SEO meta 与结构化数据。

规格见仓库根目录 `docs/SPEC.md`。
