import { useEffect, useState } from "react"
import { Link, NavLink, Navigate, Route, Routes, useLocation } from "react-router-dom"
import { Banknote, BookMarked, CircleUserRound, Database, FlaskConical, History, Layers, LineChart, LogOut, Menu, MessageSquareText, NotebookPen, Send, Target, Upload, UserCog } from "lucide-react"
import { getMe, logout, type Me } from "@/api/auth"
import { APP_VERSION, checkVersion, type VersionCheckResult } from "@/api/versions"
import { ConnectionBanner } from "@/components/connection-banner"
import { Starfield } from "@/components/starfield"
import { ExportMenu } from "@/components/export-menu"
import { ThemeToggle } from "@/components/theme-toggle"
import { Toaster } from "@/components/ui/sonner"
import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { subscribeUnauthorized } from "@/lib/http"
import { loadCalendar } from "@/lib/date"
import { loadDatasetMetadata } from "@/lib/datasets"
import MetricsChart from "@/pages/MetricsChart"
import Landing from "@/pages/Landing"
import { Login } from "@/pages/Login"
import ReviewNotes from "@/pages/ReviewNotes"
import TrackingPage from "@/pages/Tracking"
import BacktestPage from "@/pages/Backtest"
import ExecutionPage from "@/pages/Execution"
import DatasourcePage from "@/pages/Datasource"
import DatasetDetailPage from "@/pages/DatasetDetail"
import CollectionRecordsPage from "@/pages/CollectionRecords"
import ImportPage from "@/pages/Import"
import ParseAdminPage from "@/pages/ParseAdmin"
import ProfilePage from "@/pages/Profile"
import UsersPage from "@/pages/Users"
import VersionsPage from "@/pages/Versions"
import ContactMessagesPage from "@/pages/ContactMessages"
import PaymentPage from "@/pages/Payment"
import { VersionUpdateBanner, VersionUpdateDialog } from "@/components/version-update-dialog"

const mobileNavItems = [
  { to: "/", label: "回顾", icon: LineChart },
  { to: "/tracking", label: "追踪", icon: Target },
  { to: "/backtest", label: "回测", icon: FlaskConical },
  { to: "/notes", label: "复盘", icon: NotebookPen },
] as const

const mobileCorePaths = new Set<string>(mobileNavItems.map((item) => item.to))

function mobilePageTitle(pathname: string): string {
  if (pathname === "/" || pathname === "/chart") return "策略回顾"
  if (pathname === "/tracking") return "策略追踪"
  if (pathname === "/backtest") return "策略回测"
  if (pathname === "/execution") return "执行队列"
  if (pathname === "/notes") return "复盘记录"
  if (pathname === "/datasource") return "数据健康"
  if (pathname === "/datasource/runs") return "采集记录"
  if (pathname.startsWith("/datasource/")) return "数据集详情"
  if (pathname === "/import") return "数据导入"
  if (pathname === "/parse-admin") return "解析维护"
  if (pathname === "/users") return "用户管理"
  if (pathname === "/versions") return "版本管理"
  if (pathname === "/contact-messages") return "联系我们"
  if (pathname === "/payment") return "支付管理"
  if (pathname === "/profile") return "个人中心"
  return "观澜"
}

const navGroups = [
  {
    title: "复盘",
    items: [
      { to: "/", label: "策略回顾", icon: LineChart, end: true },
      { to: "/tracking", label: "策略追踪", icon: Target, end: false },
      { to: "/backtest", label: "策略回测", icon: FlaskConical, end: false },
      { to: "/execution", label: "执行队列", icon: Send, end: true },
      { to: "/notes", label: "复盘记录", icon: NotebookPen, end: false },
    ],
  },
  {
    title: "数据",
    items: [
      { to: "/datasource", label: "数据健康", icon: Database, end: true },
      { to: "/datasource/runs", label: "采集记录", icon: History, end: false },
      { to: "/import", label: "数据导入", icon: Upload, end: true },
      { to: "/parse-admin", label: "解析维护", icon: BookMarked, end: true },
    ],
  },
] as const

const adminNavGroup = {
  title: "管理",
  items: [
    { to: "/users", label: "用户管理", icon: UserCog, end: true },
    { to: "/versions", label: "版本管理", icon: Layers, end: true },
    { to: "/contact-messages", label: "联系我们", icon: MessageSquareText, end: true },
    { to: "/payment", label: "支付管理", icon: Banknote, end: true },
  ],
} as const

function ChartRedirect() {
  const { search } = useLocation()
  return <Navigate to={{ pathname: "/", search }} replace />
}

function LoginRedirect() {
  const { pathname, search } = useLocation()
  const next = `${pathname}${search}`
  return <Navigate to={`/login?next=${encodeURIComponent(next)}`} replace />
}

function App() {
  const { pathname } = useLocation()
  const pageTitle = mobilePageTitle(pathname)
  const moreActive = !mobileCorePaths.has(pathname) && pathname !== "/chart"
  const [menuOpen, setMenuOpen] = useState(false)
  const [me, setMe] = useState<Me | null>(null)
  const [authReady, setAuthReady] = useState(false)
  const [calReady, setCalReady] = useState(false)
  const [versionCheck, setVersionCheck] = useState<VersionCheckResult | null>(null)
  const [versionBannerDismissed, setVersionBannerDismissed] = useState(false)

  useEffect(() => {
    let cancelled = false
    getMe()
      .then((user) => {
        if (!cancelled) setMe(user)
      })
      .catch(() => {
        if (!cancelled) setMe(null)
      })
      .finally(() => {
        if (!cancelled) setAuthReady(true)
      })
    return () => {
      cancelled = true
    }
  }, [])

  useEffect(() => subscribeUnauthorized(() => setMe(null)), [])

  useEffect(() => {
    let cancelled = false
    checkVersion("web", "web", APP_VERSION)
      .then((res) => {
        if (!cancelled) setVersionCheck(res)
      })
      .catch(() => {
        // Version check is advisory at startup; connectivity is handled by the
        // connection banner.
      })
    return () => {
      cancelled = true
    }
  }, [])

  useEffect(() => {
    if (!me) return
    let cancelled = false
    Promise.all([loadCalendar(), loadDatasetMetadata()])
      .then(() => {
        if (!cancelled) setCalReady(true)
      })
      .catch(() => {
        if (!cancelled) setCalReady(false)
      })
    return () => {
      cancelled = true
    }
  }, [me])

  async function onLogout() {
    try {
      await logout()
    } finally {
      setMe(null)
    }
  }

  if (!authReady) {
    return (
      <div className="flex h-dvh items-center justify-center bg-background text-muted-foreground">
        加载中…
      </div>
    )
  }

  if (!me) {
    return (
      <>
        <Routes>
          <Route path="/" element={<Landing />} />
          <Route path="/login" element={<Login onSuccess={setMe} />} />
          <Route path="*" element={<LoginRedirect />} />
        </Routes>
        <VersionUpdateDialog check={versionCheck} />
        <Toaster />
      </>
    )
  }

  if (!calReady) {
    return (
      <div className="flex h-dvh items-center justify-center bg-background text-muted-foreground">
        加载中…
      </div>
    )
  }

  const isAdmin = me.role === "admin"
  const visibleGroups = isAdmin ? [...navGroups, adminNavGroup] : [navGroups[0]]

  return (
    <div className="workbench-shell site-shell relative flex h-dvh overflow-hidden bg-background text-foreground max-md:flex-col">
      <div className="site-canvas pointer-events-none fixed inset-0 z-0 overflow-hidden" aria-hidden="true">
        <div className="site-grid-bg absolute inset-0 opacity-80" />
        <div className="site-dots absolute inset-0 opacity-70" />
        <Starfield className="absolute inset-0 size-full opacity-80" />
        <div
          className="absolute inset-x-0 top-[-20%] h-[70vh]"
          style={{ background: "var(--gx-atmo-top)" }}
        />
        <div
          className="absolute inset-x-0 bottom-0 h-[50vh]"
          style={{ background: "var(--gx-atmo-bottom)" }}
        />
        <div className="site-orbit absolute top-1/2 left-1/2 size-[960px] -translate-x-1/2 -translate-y-1/2 rounded-full opacity-60" />
        <div className="site-orbit-dashed absolute top-1/2 left-1/2 size-[700px] -translate-x-1/2 -translate-y-1/2 rounded-full opacity-50" />
      </div>

      <aside className="relative z-10 hidden w-64 shrink-0 flex-col p-3 pr-0 md:flex">
        <div className="workbench-sidebar site-glass flex min-h-0 flex-1 flex-col overflow-hidden rounded-[24px]">
          <div className="flex h-16 items-center gap-3 border-b border-border px-4">
            <span className="grid size-8 shrink-0 place-items-center rounded-full bg-primary text-primary-foreground shadow-[var(--gx-cta-shadow)]">
              <LineChart className="size-4" />
            </span>
            <div className="min-w-0">
              <div className="font-heading text-[15px] leading-tight font-semibold tracking-tight">观澜</div>
              <div className="mt-0.5 truncate font-mono text-[9px] tracking-[0.18em] text-muted-foreground uppercase">
                Strategy OS · v{APP_VERSION}
              </div>
            </div>
          </div>
          <nav className="flex-1 space-y-5 overflow-y-auto px-3 py-4">
            {visibleGroups.map((group) => (
              <div key={group.title}>
                <div className="px-2.5 pb-2 font-mono text-[10px] tracking-[0.16em] text-muted-foreground uppercase">
                  {group.title}
                </div>
                <div className="grid gap-1">
                  {group.items.map((item) => (
                    <NavLink
                      key={item.to}
                      to={item.to}
                      end={item.end}
                      className={({ isActive }) =>
                        [
                          "group relative inline-flex min-h-9 items-center gap-2.5 rounded-full border px-3 text-[13px] transition-colors",
                          isActive
                            ? "border-border bg-[var(--ui-surface-hover)] font-medium text-foreground shadow-[var(--gx-shadow-xs)]"
                            : "border-transparent text-sidebar-foreground hover:bg-[var(--ui-surface-subtle)] hover:text-foreground",
                        ].join(" ")
                      }
                    >
                      <item.icon className="size-4" />
                      {item.label}
                    </NavLink>
                  ))}
                </div>
              </div>
            ))}
          </nav>
          <div className="flex items-center gap-1 border-t border-border px-2.5 py-2.5">
            <Link
              to="/profile"
              className="flex min-w-0 flex-1 items-center gap-2 rounded-full px-1 py-1 transition-colors hover:bg-[var(--ui-surface-hover)]"
              title="个人中心"
            >
              <span className="grid size-7 shrink-0 place-items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] text-[11px] font-semibold uppercase">
                {me.username.slice(0, 1)}
              </span>
              <span className="min-w-0">
                <span className="block truncate text-xs font-medium text-foreground">{me.name}</span>
                <span className="block truncate font-mono text-[9px] text-muted-foreground">@{me.username}</span>
              </span>
            </Link>
            <ExportMenu />
            <ThemeToggle />
            <Button type="button" variant="ghost" size="icon" aria-label="退出" onClick={() => void onLogout()}>
              <LogOut />
            </Button>
          </div>
        </div>
      </aside>

      <div className="relative z-10 flex min-h-0 min-w-0 flex-1 flex-col max-md:min-h-0 md:p-3">
        <div className="workbench-frame flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden max-md:min-h-0">
          <header className="flex min-h-12 shrink-0 items-center justify-between gap-2 border-b border-border bg-[var(--gx-glass-soft-bg)] px-3 pt-[env(safe-area-inset-top)] backdrop-blur-xl md:hidden">
            <span className="flex min-w-0 items-center gap-2">
              <span className="grid size-7 shrink-0 place-items-center rounded-full bg-primary text-primary-foreground">
                <LineChart className="size-3.5" />
              </span>
              <span className="text-sm font-semibold tracking-tight">观澜</span>
              <span className="text-muted-foreground/35">/</span>
              <span className="truncate text-xs font-medium text-muted-foreground">{pageTitle}</span>
            </span>
          </header>
          {!versionBannerDismissed ? (
            <VersionUpdateBanner
              check={versionCheck}
              onDismiss={() => setVersionBannerDismissed(true)}
            />
          ) : null}
          <ConnectionBanner />
          <main className="flex min-h-0 flex-1 flex-col overflow-hidden px-4 py-4 md:px-7 md:py-6 max-md:overflow-x-hidden max-md:overflow-y-auto max-md:px-3 max-md:py-3 max-md:pb-4 max-md:overscroll-contain">
            <div className="mx-auto flex min-h-0 w-full max-w-7xl min-w-0 flex-1 flex-col max-md:min-h-full max-md:flex-none">
              <Routes>
                <Route path="/" element={<MetricsChart />} />
                <Route path="/chart" element={<ChartRedirect />} />
                <Route path="/tracking" element={<TrackingPage />} />
                <Route path="/backtest" element={<BacktestPage />} />
                <Route path="/execution" element={<ExecutionPage />} />
                <Route path="/notes" element={<ReviewNotes />} />
                <Route path="/profile" element={<ProfilePage me={me} onMeChange={setMe} />} />
                <Route path="/datasource" element={isAdmin ? <DatasourcePage /> : <Navigate to="/" replace />} />
                <Route path="/datasource/runs" element={isAdmin ? <CollectionRecordsPage /> : <Navigate to="/" replace />} />
                <Route path="/import" element={isAdmin ? <ImportPage /> : <Navigate to="/" replace />} />
                <Route path="/parse-admin" element={isAdmin ? <ParseAdminPage /> : <Navigate to="/" replace />} />
                <Route path="/users" element={isAdmin ? <UsersPage /> : <Navigate to="/" replace />} />
                <Route path="/versions" element={isAdmin ? <VersionsPage /> : <Navigate to="/" replace />} />
                <Route path="/contact-messages" element={isAdmin ? <ContactMessagesPage /> : <Navigate to="/" replace />} />
                <Route path="/payment" element={isAdmin ? <PaymentPage /> : <Navigate to="/" replace />} />
                <Route path="/datasource/data" element={isAdmin ? <Navigate to="/datasource" replace /> : <Navigate to="/" replace />} />
                <Route path="/datasource/:dataset" element={isAdmin ? <DatasetDetailPage /> : <Navigate to="/" replace />} />
                <Route path="/schedule" element={isAdmin ? <Navigate to="/datasource/runs" replace /> : <Navigate to="/" replace />} />
                <Route path="/login" element={<Navigate to="/" replace />} />
                <Route path="*" element={<Navigate to="/" replace />} />
              </Routes>
            </div>
          </main>
        </div>
      </div>

      <nav
        aria-label="手机端主导航"
        className="relative z-10 shrink-0 border-t border-border bg-[var(--gx-glass-bg)] pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden"
      >
        <div className="grid grid-cols-5">
          {mobileNavItems.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end
              className={({ isActive }) =>
                [
                  "flex min-h-14 flex-col items-center justify-center gap-1 text-[11px] transition-colors",
                  isActive ? "font-medium text-foreground" : "text-muted-foreground",
                ].join(" ")
              }
            >
              {({ isActive }) => (
                <>
                  <span
                    className={[
                      "grid size-7 place-items-center rounded-full transition-colors",
                      isActive ? "bg-[var(--ui-surface-hover)]" : "",
                    ].join(" ")}
                  >
                    <item.icon className="size-4.5" />
                  </span>
                  {item.label}
                </>
              )}
            </NavLink>
          ))}
          <button
            type="button"
            onClick={() => setMenuOpen(true)}
            className={[
              "flex min-h-14 flex-col items-center justify-center gap-1 text-[11px] transition-colors",
              moreActive ? "font-medium text-foreground" : "text-muted-foreground",
            ].join(" ")}
            aria-label="打开更多菜单"
            aria-expanded={menuOpen}
          >
            <span
              className={[
                "grid size-7 place-items-center rounded-full transition-colors",
                moreActive ? "bg-[var(--ui-surface-hover)]" : "",
              ].join(" ")}
            >
              <Menu className="size-4.5" />
            </span>
            更多
          </button>
        </div>
      </nav>

      <Sheet open={menuOpen} onOpenChange={setMenuOpen}>
        <SheetContent side="right" className="overflow-y-auto md:hidden">
          <SheetHeader>
            <SheetTitle>菜单</SheetTitle>
          </SheetHeader>
          <nav className="grid gap-4 px-4">
            {visibleGroups.map((group) => (
              <div key={group.title}>
                <div className="px-2 pb-1.5 font-mono text-[10px] tracking-[0.16em] text-muted-foreground uppercase">
                  {group.title}
                </div>
                <div className="grid gap-1">
                  {group.items.map((item) => (
                    <NavLink
                      key={item.to}
                      to={item.to}
                      end={item.end}
                      onClick={() => setMenuOpen(false)}
                      className={({ isActive }) =>
                        [
                          "inline-flex min-h-11 items-center gap-2.5 rounded-full border px-3 text-sm transition-colors",
                          isActive
                            ? "border-border bg-[var(--ui-surface-hover)] font-medium text-foreground"
                            : "border-transparent text-sidebar-foreground hover:bg-[var(--ui-surface-subtle)]",
                        ].join(" ")
                      }
                    >
                      <item.icon className="size-4" />
                      {item.label}
                    </NavLink>
                  ))}
                </div>
              </div>
            ))}
          </nav>
          <div className="mt-4 grid gap-3 border-t border-border px-4 py-3 pb-[calc(env(safe-area-inset-bottom)+1rem)]">
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">导出数据</span>
              <ExportMenu />
            </div>
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">主题</span>
              <ThemeToggle />
            </div>
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">当前前端版本</span>
              <span className="font-mono text-xs text-muted-foreground">v{APP_VERSION}</span>
            </div>
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">账号</span>
              <div className="flex items-center gap-2">
                <Link
                  to="/profile"
                  onClick={() => setMenuOpen(false)}
                  className="inline-flex h-8 items-center gap-1.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] px-3 text-xs font-medium text-foreground transition-colors hover:bg-[var(--ui-surface-hover)]"
                >
                  <CircleUserRound className="size-3.5" />
                  个人中心
                </Link>
                <Button type="button" variant="outline" size="sm" onClick={() => void onLogout()}>
                  <LogOut />
                  退出
                </Button>
              </div>
            </div>
          </div>
        </SheetContent>
      </Sheet>
      <VersionUpdateDialog check={versionCheck} />
      <Toaster />
    </div>
  )
}

export default App
