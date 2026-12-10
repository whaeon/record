import { useEffect, useState } from "react"
import { NavLink, Navigate, Route, Routes, useLocation } from "react-router-dom"
import { CalendarClock, Database, History, LineChart, LogOut, Menu, NotebookPen, Search, TableProperties } from "lucide-react"
import { getMe, logout, type Me } from "@/api/auth"
import { ConnectionBanner } from "@/components/connection-banner"
import { DataStatusBar } from "@/components/data-status-bar"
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
import MetricsChart from "@/pages/MetricsChart"
import { Login } from "@/pages/Login"
import ReviewNotes from "@/pages/ReviewNotes"
import DatasourcePage from "@/pages/Datasource"
import DatasourceRunsPage from "@/pages/DatasourceRuns"
import DatasourceDataPage from "@/pages/DatasourceData"
import SchedulerPage from "@/pages/Scheduler"
import StocksPage from "@/pages/Stocks"

const navGroups = [
  {
    title: "复盘",
    items: [
      { to: "/", label: "策略回顾", icon: LineChart, end: true },
      { to: "/stocks", label: "个股搜索", icon: Search, end: false },
      { to: "/notes", label: "复盘记录", icon: NotebookPen, end: false },
    ],
  },
  {
    title: "数据",
    items: [
      { to: "/datasource", label: "数据源", icon: Database, end: true },
      { to: "/datasource/runs", label: "运行记录", icon: History, end: false },
      { to: "/datasource/data", label: "数据浏览", icon: TableProperties, end: false },
      { to: "/schedule", label: "定时调度", icon: CalendarClock, end: false },
    ],
  },
] as const

function ChartRedirect() {
  const { search } = useLocation()
  return <Navigate to={{ pathname: "/", search }} replace />
}

function App() {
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
    loadCalendar()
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
        <Login onSuccess={setMe} />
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
    <div className="flex h-dvh overflow-hidden bg-background text-foreground">
      <aside className="hidden w-56 shrink-0 flex-col border-r bg-background md:flex">
        <div className="flex h-14 items-center border-b px-4 font-medium">交易复盘</div>
        <nav className="flex-1 space-y-4 overflow-y-auto px-2 py-3">
          {navGroups.map((group) => (
            <div key={group.title}>
              <div className="px-3 pb-1 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
                {group.title}
              </div>
              <div className="grid gap-0.5">
                {group.items.map((item) => (
                  <NavLink
                    key={item.to}
                    to={item.to}
                    end={item.end}
                    className={({ isActive }) =>
                      [
                        "inline-flex min-h-10 items-center gap-2 rounded-lg px-3 text-sm",
                        isActive
                          ? "bg-muted font-medium text-foreground"
                          : "text-muted-foreground hover:bg-muted/60 hover:text-foreground",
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
        <div className="flex items-center gap-1 border-t px-2 py-2">
          <ExportMenu />
          <ThemeToggle />
          <div className="flex-1" />
          <Button type="button" variant="ghost" size="icon" aria-label="退出" onClick={() => void onLogout()}>
            <LogOut />
          </Button>
        </div>
      </aside>

      <div className="flex min-h-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center justify-between gap-3 border-b px-4 md:hidden">
          <span className="font-medium">交易复盘</span>
          <Button
            type="button"
            variant="outline"
            size="icon"
            aria-label="打开菜单"
            onClick={() => setMenuOpen(true)}
          >
            <Menu />
          </Button>
        </header>
        <ConnectionBanner />
        <DataStatusBar />
        <main className="flex min-h-0 flex-1 flex-col overflow-hidden px-4 py-3 md:px-6 md:py-4">
          <div className="mx-auto flex min-h-0 w-full max-w-6xl flex-1 flex-col">
            <Routes>
              <Route path="/" element={<MetricsChart />} />
              <Route path="/chart" element={<ChartRedirect />} />
              <Route path="/stocks" element={<StocksPage />} />
              <Route path="/notes" element={<ReviewNotes />} />
              <Route path="/datasource" element={<DatasourcePage />} />
              <Route path="/datasource/runs" element={<DatasourceRunsPage />} />
              <Route path="/datasource/data" element={<DatasourceDataPage />} />
              <Route path="/schedule" element={<SchedulerPage />} />
            </Routes>
          </div>
        </main>
      </div>

      <Sheet open={menuOpen} onOpenChange={setMenuOpen}>
        <SheetContent side="right" className="md:hidden">
          <SheetHeader>
            <SheetTitle>菜单</SheetTitle>
          </SheetHeader>
          <nav className="grid gap-4 px-4">
            {navGroups.map((group) => (
              <div key={group.title}>
                <div className="px-3 pb-1 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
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
                          "inline-flex min-h-11 items-center gap-2 rounded-lg px-3 text-sm",
                          isActive
                            ? "bg-muted text-foreground"
                            : "text-muted-foreground",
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
          <div className="mt-4 grid gap-3 border-t px-4 py-3">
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
