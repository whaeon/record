import { Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { getLegalDocument } from "../../services/legal"
import type { LegalDocument } from "../../types/api"
import { ApiError, getErrorMessage } from "../../utils/request"

export default function LegalPage() {
  const [key, setKey] = useState("about")
  const [doc, setDoc] = useState<LegalDocument | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState("")

  const load = useCallback(async (targetKey: string) => {
    setLoading(true)
    setError("")
    try {
      const res = await getLegalDocument(targetKey)
      setDoc(res)
      Taro.setNavigationBarTitle({ title: res.title })
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载文档失败"))
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useLoad((options: Record<string, string | undefined>) => {
    const target = options.key ? decodeURIComponent(options.key) : "about"
    setKey(target)
    void load(target)
  })

  return (
    <PageShell fab={false}>
      {loading ? <LoadingPanel title="正在加载文档" /> : null}
      {!loading && error ? <ErrorPanel title="文档加载失败" desc={error} onRetry={() => void load(key)} /> : null}
      {!loading && doc ? (
        <>
          <View className="gl-legal-summary">
            <View className="gl-legal-doc-title">{doc.title}</View>
            <View className="gl-legal-summary-text">{doc.summary}</View>
            <View className="gl-legal-meta">版本 v{doc.version} · 生效日期 {doc.effective_date}</View>
          </View>
          {doc.sections.map((section, idx) => (
            <View className="gl-card gl-legal-section" key={`${doc.key}-${idx}`}>
              <View className="gl-legal-heading">{section.heading}</View>
              {(section.paragraphs || []).map((p, i) => (
                <Text className="gl-legal-p" key={`p-${i}`} userSelect>{p}</Text>
              ))}
              {(section.bullets || []).map((b, i) => (
                <View className="gl-legal-bullet" key={`b-${i}`}>
                  <Text className="gl-legal-dot">·</Text>
                  <Text className="gl-legal-bullet-text" userSelect>{b}</Text>
                </View>
              ))}
            </View>
          ))}
        </>
      ) : null}
    </PageShell>
  )
}
