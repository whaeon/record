import { Button, Input, Text, Textarea, View } from "@tarojs/components"
import Taro, { useLoad, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { EmptyPanel, ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { createStrategy, deleteStrategy, listStrategies, setStrategyActive, updateStrategy } from "../../services/strategies"
import type { Strategy } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatDateTime } from "../../utils/format"
import { membershipLimitError, type MembershipLimitInfo } from "../../utils/membership"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

interface StrategyView {
  id: number
  name: string
  detail: string
  active: boolean
  updatedText: string
}

function mapStrategy(s: Strategy): StrategyView {
  return {
    id: s.id,
    name: s.name,
    detail: s.current_detail || "",
    active: !!s.is_active,
    updatedText: s.updated_at ? formatDateTime(s.updated_at) : "—",
  }
}

function strategyError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.code === "parser_unavailable") return "解析服务不可用，请稍后重试"
    if (err.status === 409 && err.message.includes("name")) return "策略名称已存在"
    if (err.status === 409) return "策略名称已存在或被引用，无法完成操作"
  }
  return getErrorMessage(err, fallback)
}

export default function StrategyManagePage() {
  const [list, setList] = useState<StrategyView[]>([])
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")
  const [formOpen, setFormOpen] = useState(false)
  const [editingId, setEditingId] = useState(0)
  const [name, setName] = useState("")
  const [detail, setDetail] = useState("")
  const [formError, setFormError] = useState("")
  const [formLimit, setFormLimit] = useState<MembershipLimitInfo | null>(null)
  const [saving, setSaving] = useState(false)
  const [togglingId, setTogglingId] = useState(0)

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const strategies = await listStrategies()
      setList(strategies.map(mapStrategy))
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(strategyError(err, "加载策略失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/strategy-manage/index")) return
    void load()
  })

  usePullDownRefresh(() => {
    void load()
  })

  const openCreate = () => {
    setFormOpen(true)
    setEditingId(0)
    setName("")
    setDetail("")
    setFormError("")
    setFormLimit(null)
  }

  const openEdit = (item: StrategyView) => {
    setFormOpen(true)
    setEditingId(item.id)
    setName(item.name)
    setDetail(item.detail)
    setFormError("")
    setFormLimit(null)
  }

  const onSave = async () => {
    const nextName = name.trim()
    const nextDetail = detail.trim()
    if (!nextName) {
      setFormError("请输入策略名称")
      return
    }
    if (!nextDetail) {
      setFormError("请输入策略条件描述")
      return
    }
    setSaving(true)
    setFormError("")
    setFormLimit(null)
    try {
      if (editingId > 0) {
        await updateStrategy(editingId, { name: nextName, current_detail: nextDetail })
        showErrorToast("策略已更新")
      } else {
        const created = await createStrategy({ name: nextName, current_detail: nextDetail })
        const warnings = created.warnings && created.warnings.length > 0 ? `；存在未识别片段：${created.warnings.join("、")}` : ""
        showErrorToast(`策略已解析并创建${warnings ? "（有未识别内容）" : ""}`)
      }
      setFormOpen(false)
      await load()
    } catch (err) {
      const limit = membershipLimitError(err)
      if (limit) {
        setFormError(limit.message)
        setFormLimit(limit)
      } else {
        setFormError(strategyError(err, "保存策略失败"))
      }
    } finally {
      setSaving(false)
    }
  }

  const onToggleActive = async (item: StrategyView) => {
    setTogglingId(item.id)
    try {
      await setStrategyActive(item.id, !item.active)
      showErrorToast(!item.active ? "策略已启用" : "策略已停用")
      await load()
    } catch (err) {
      showErrorToast(strategyError(err, "更新策略状态失败"))
    } finally {
      setTogglingId(0)
    }
  }

  const onDelete = (item: StrategyView) => {
    Taro.showModal({
      title: "删除策略",
      content: `确认删除「${item.name}」？关联指标与命中池快照会一起删除，且不可恢复。`,
      confirmText: "删除",
      confirmColor: "#dc2626",
      success: (res) => {
        if (!res.confirm) return
        deleteStrategy(item.id)
          .then(async () => {
            showErrorToast("策略已删除")
            if (editingId === item.id) setFormOpen(false)
            await load()
          })
          .catch((err) => showErrorToast(strategyError(err, "删除策略失败")))
      },
    })
  }

  return (
    <PageShell fab>
      <View className="gl-page-tools">
        <Button className="gl-btn secondary small" onClick={openCreate}>＋ 新建策略</Button>
      </View>
      {formOpen ? (
        <View className="gl-card gl-entry-panel">
          <View className="gl-section-head">
            <Text className="gl-section-title">{editingId ? "编辑策略" : "新建策略"}</Text>
            <Text className="gl-section-note">{editingId ? `策略 #${editingId}` : "自然语言条件"}</Text>
          </View>
          <View className="gl-field">
            <Text className="gl-label">策略名称</Text>
            <Input className="gl-input" value={name} placeholder="例如 首板强趋势" placeholderClass="gl-placeholder" maxlength={60} onInput={(e) => setName(e.detail.value)} />
          </View>
          <View className="gl-field">
            <Text className="gl-label">条件描述</Text>
            <Textarea
              className="gl-textarea"
              value={detail}
              placeholder="用自然语言描述选股条件，例如：非ST，股价 20 元以下，近 5 日曾涨停"
              placeholderClass="gl-placeholder"
              maxlength={2000}
              onInput={(e) => setDetail(e.detail.value)}
            />
          </View>
          {formError ? <View className="gl-field-error">{formError}</View> : null}
          {formLimit ? (
            <View className="gl-limit-cta" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
              查看会员权益与额度 →
            </View>
          ) : null}
          <View className="gl-form-actions">
            <Button className="gl-btn secondary" onClick={() => { setFormOpen(false); setFormError(""); setFormLimit(null) }} disabled={saving}>取消</Button>
            <Button className="gl-btn" loading={saving} disabled={saving} onClick={onSave}>保存策略</Button>
          </View>
        </View>
      ) : null}

      {loading && !loaded ? <LoadingPanel title="正在加载策略" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="策略加载失败" desc={error} onRetry={() => void load()} /> : null}
      {loaded && list.length === 0 ? (
        <EmptyPanel title="还没有交易策略" desc="创建第一条策略后，即可进行指标计算、追踪与回测。" actionLabel="新建策略" onAction={openCreate} />
      ) : null}
      {loaded && list.length > 0 ? (
        <View className="gl-card">
          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-section-head">
            <Text className="gl-section-title">我的策略</Text>
            <Text className="gl-section-note">{list.length} 个</Text>
          </View>
          {list.map((item) => (
            <View className="gl-strategy-item" key={item.id}>
              <View className="gl-strategy-title-row">
                <View className="gl-grow">
                  <Text className="gl-strategy-name">{item.name}</Text>
                  <View className="gl-strategy-detail">{item.detail}</View>
                </View>
                <Text className={`gl-badge ${item.active ? "success" : "neutral"}`}>{item.active ? "启用中" : "已停用"}</Text>
              </View>
              <View className="gl-strategy-actions">
                <Button className="gl-btn secondary small" onClick={() => openEdit(item)}>编辑</Button>
                <Button className="gl-btn secondary small" loading={togglingId === item.id} onClick={() => void onToggleActive(item)}>
                  {item.active ? "停用" : "启用"}
                </Button>
                <Button className="gl-btn ghost" style={{ color: "var(--danger)" }} onClick={() => onDelete(item)}>删除</Button>
                <Text className="gl-strategy-time gl-mono" style={{ marginLeft: "auto" }}>{item.updatedText}</Text>
              </View>
            </View>
          ))}
        </View>
      ) : null}
    </PageShell>
  )
}
