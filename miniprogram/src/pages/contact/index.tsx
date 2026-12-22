import { Button, Input, Text, Textarea, View } from "@tarojs/components"
import Taro from "@tarojs/taro"
import { useState } from "react"
import { PageShell } from "../../components/PageShell"
import { submitContactMessage, type ContactCategory } from "../../services/contact"
import { getStoredUser } from "../../utils/session"
import { ApiError, getErrorMessage } from "../../utils/request"

const CATEGORIES: Array<{ key: ContactCategory; label: string }> = [
  { key: "suggestion", label: "功能建议" },
  { key: "bug", label: "问题反馈" },
  { key: "data", label: "数据疑问" },
  { key: "other", label: "其他" },
]

export default function ContactPage() {
  const [category, setCategory] = useState<ContactCategory>("suggestion")
  const [contact, setContact] = useState("")
  const [content, setContent] = useState("")
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState("")
  const [submitted, setSubmitted] = useState(false)
  const user = getStoredUser()

  const onSubmit = async () => {
    const text = content.trim()
    if (text.length < 5) {
      setError("请至少填写 5 个字的反馈内容")
      return
    }
    if (text.length > 2000) {
      setError("反馈内容不能超过 2000 字")
      return
    }
    setSubmitting(true)
    setError("")
    try {
      await submitContactMessage({ category, contact: contact.trim(), content: text })
      setSubmitted(true)
    } catch (err) {
      let message = getErrorMessage(err, "提交反馈失败，请稍后重试")
      if (err instanceof ApiError && err.status === 400) message = "反馈内容无效，请检查后重试"
      setError(message)
    } finally {
      setSubmitting(false)
    }
  }

  const resetForm = () => {
    setCategory("suggestion")
    setContact("")
    setContent("")
    setError("")
    setSubmitted(false)
  }

  return (
    <PageShell fab={false}>
      {submitted ? (
        <View className="gl-card">
          <View className="gl-state">
            <View className="gl-state-title">反馈已收到</View>
            <View className="gl-state-desc">感谢你的反馈，我们会认真查看并持续改进观澜。</View>
            <View className="gl-form-actions gl-contact-success-actions">
              <Button className="gl-btn secondary" onClick={resetForm}>继续反馈</Button>
              <Button className="gl-btn" onClick={() => Taro.navigateBack()}>返回</Button>
            </View>
          </View>
        </View>
      ) : (
        <View className="gl-card">
          <View className="gl-section-head">
            <Text className="gl-section-title">提交反馈</Text>
            <Text className="gl-section-note">{user ? `当前账号 @${user.username}` : "游客反馈"}</Text>
          </View>
          <View className="gl-info-text">
            欢迎反馈使用中的问题、数据疑问或功能建议。反馈仅用于产品改进；涉及证券投资咨询、荐股等问题恕不回复。
          </View>

          <View className="gl-field gl-mt-24">
            <Text className="gl-label">反馈类型</Text>
            <View className="gl-chip-row gl-contact-category">
              {CATEGORIES.map((item) => (
                <View key={item.key} className={`gl-chip ${category === item.key ? "active" : ""}`} onClick={() => setCategory(item.key)}>
                  {item.label}
                </View>
              ))}
            </View>
          </View>

          <View className="gl-field">
            <Text className="gl-label">联系方式（选填）</Text>
            <Input
              className="gl-input"
              value={contact}
              placeholder="邮箱 / 微信号，便于回复你"
              placeholderClass="gl-placeholder"
              maxlength={120}
              onInput={(e) => setContact(e.detail.value)}
            />
          </View>

          <View className="gl-field">
            <Text className="gl-label">反馈内容</Text>
            <Textarea
              className="gl-textarea gl-contact-textarea"
              value={content}
              placeholder="描述问题、建议或数据疑问（5-2000字）"
              placeholderClass="gl-placeholder"
              maxlength={2000}
              onInput={(e) => setContent(e.detail.value)}
            />
            <View className="gl-contact-count">{content.length} / 2000</View>
          </View>

          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-action-wrap">
            <Button className="gl-btn" loading={submitting} disabled={submitting} onClick={onSubmit}>提交反馈</Button>
          </View>
        </View>
      )}
    </PageShell>
  )
}
