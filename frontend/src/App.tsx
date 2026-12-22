import { useEffect, useState } from "react"
import { NavLink, Navigate, Route, Routes, useLocation } from "react-router-dom"
import { BookMarked, Database, FlaskConical, History, LineChart, LogOut, Menu, NotebookPen, Target, Upload } from "lucide-react"
import { getMe, logout, type Me } from "@/api/auth"
import { ConnectionBanner } from "@/components/connection-banner"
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
import DatasourcePage from "@/pages/Datasource"
import DatasetDetailPage from "@/pages/DatasetDetail"
import CollectionRecordsPage from "@/pages/CollectionRecords"
import ImportPage from "@/pages/Import"
import ParseAdminPage from "@/pages/ParseAdmin"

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
  if (pathname === "/notes") return "复盘记录"
  if (pathname === "/datasource") return "数据健康"
  if (pathname === "/datasource/runs") return "采集记录"
  if (pathname.startsWith("/datasource/")) return "数据集详情"
  if (pathname === "/import") return "数据导入"
  if (pathname === "/parse-admin") return "解析维护"
  return "观澜"
}

const navGroups = [
  {
    title: "复盘",
    items: [
      { to: "/", label: "策略回顾", icon: LineChart, end: true },
      { to: "/tracking", label: "策略追踪", icon: Target, end: false },
      { to: "/backtest", label: "策略回测", icon: FlaskConical, end: false },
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

  return (
    <div className="flex h-dvh overflow-hidden bg-background text-foreground max-md:flex-col">
      <aside className="hidden w-60 shrink-0 flex-col border-r border-sidebar-border bg-sidebar md:flex">
        <div className="flex h-16 items-center gap-2.5 border-b border-sidebar-border px-4">
          <span className="grid size-8 place-items-center rounded-lg bg-primary text-primary-foreground shadow-sm">
            <LineChart className="size-4" />
          </span>
          <span className="font-heading text-[15px] font-semibold tracking-tight">观澜</span>
        </div>
        <nav className="flex-1 space-y-5 overflow-y-auto px-3 py-4">
          {navGroups.map((group) => (
            <div key={group.title}>
              <div className="px-2.5 pb-1.5 text-[10px] font-medium tracking-[0.14em] text-muted-foreground/80 uppercase">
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
                        "group relative inline-flex min-h-9 items-center gap-2.5 rounded-lg px-2.5 text-[13px] transition-colors",
                        isActive
                          ? "bg-sidebar-accent font-medium text-sidebar-accent-foreground"
                          : "text-sidebar-foreground/75 hover:bg-sidebar-accent/60 hover:text-sidebar-accent-foreground",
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
        <div className="flex items-center gap-1 border-t border-sidebar-border px-3 py-2.5">
          <ExportMenu />
          <ThemeToggle />
          <div className="flex-1" />
          <Button type="button" variant="ghost" size="icon" aria-label="退出" onClick={() => void onLogout()}>
            <LogOut />
          </Button>
        </div>
      </aside>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col max-md:min-h-0">
        <header className="flex min-h-12 shrink-0 items-center justify-between gap-2 border-b bg-background/95 px-3 pt-[env(safe-area-inset-top)] backdrop-blur md:hidden">
          <span className="flex min-w-0 items-center gap-2">
            <span className="grid size-6 place-items-center rounded-md bg-primary text-primary-foreground">
              <LineChart className="size-3.5" />
            </span>
            <span className="text-sm font-semibold tracking-tight">观澜</span>
            <span className="text-muted-foreground/35">/</span>
            <span className="truncate text-xs font-medium text-muted-foreground">{pageTitle}</span>
          </span>
        </header>
        <ConnectionBanner />
        <main className="flex min-h-0 flex-1 flex-col overflow-hidden px-4 py-4 md:px-8 md:py-6 max-md:overflow-x-hidden max-md:overflow-y-auto max-md:px-3 max-md:py-3 max-md:pb-4 max-md:overscroll-contain">
          <div className="mx-auto flex min-h-0 w-full max-w-7xl min-w-0 flex-1 flex-col max-md:min-h-full max-md:flex-none">
            <Routes>
              <Route path="/" element={<MetricsChart />} />
              <Route path="/chart" element={<ChartRedirect />} />
              <Route path="/tracking" element={<TrackingPage />} />
              <Route path="/backtest" element={<BacktestPage />} />
              <Route path="/notes" element={<ReviewNotes />} />
              <Route path="/datasource" element={<DatasourcePage />} />
              <Route path="/datasource/runs" element={<CollectionRecordsPage />} />
              <Route path="/import" element={<ImportPage />} />
              <Route path="/parse-admin" element={<ParseAdminPage />} />
              <Route path="/datasource/data" element={<Navigate to="/datasource" replace />} />
              <Route path="/datasource/:dataset" element={<DatasetDetailPage />} />
              <Route path="/schedule" element={<Navigate to="/datasource/runs" replace />} />
              <Route path="/login" element={<Navigate to="/" replace />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </div>
        </main>
      </div>

      <nav
        aria-label="手机端主导航"
        className="shrink-0 border-t border-border/70 bg-background/95 pb-[env(safe-area-inset-bottom)] backdrop-blur md:hidden"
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
                  isActive ? "font-medium text-primary" : "text-muted-foreground",
                ].join(" ")
              }
            >
              <item.icon className="size-5" />
              {item.label}
            </NavLink>
          ))}
          <button
            type="button"
            onClick={() => setMenuOpen(true)}
            className={[
              "flex min-h-14 flex-col items-center justify-center gap-1 text-[11px] transition-colors",
              moreActive ? "font-medium text-primary" : "text-muted-foreground",
            ].join(" ")}
            aria-label="打开更多菜单"
            aria-expanded={menuOpen}
          >
            <Menu className="size-5" />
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
            {navGroups.map((group) => (
              <div key={group.title}>
                <div className="px-2 pb-1 text-[10px] font-medium tracking-[0.14em] text-muted-foreground/80 uppercase">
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
                          "inline-flex min-h-11 items-center gap-2.5 rounded-lg px-3 text-sm transition-colors",
                          isActive
                            ? "bg-sidebar-accent font-medium text-sidebar-accent-foreground"
                            : "text-sidebar-foreground/80 hover:bg-sidebar-accent/60",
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
          <div className="mt-4 grid gap-3 border-t px-4 py-3 pb-[calc(env(safe-area-inset-bottom)+1rem)]">
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">导出数据</span>
              <ExportMenu />
            </div>
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">主题</span>
              <ThemeToggle />
            </div>
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm text-muted-foreground">账号</span>
              <Button type="button" variant="outline" onClick={() => void onLogout()}>
                <LogOut />
                退出
              </Button>
            </div>
          </div>
        </SheetContent>
      </Sheet>
      <Toaster />
    </div>
  )
}

export default App
