import { Button, Input, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useState } from "react"
import { PageShell } from "../../components/PageShell"
import { getMe, updateMe } from "../../services/auth"
import type { Me } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { getStoredUser } from "../../utils/session"
import { getErrorMessage, showErrorToast } from "../../utils/request"

const EMPTY_USER: Me = { id: 0, username: "", name: "", role: "user", status: "active" }

export default function ProfileEditPage() {
  const [authorized, setAuthorized] = useState(true)
  const [user, setUser] = useState<Me>(getStoredUser() || EMPTY_USER)
  const [displayName, setDisplayName] = useState((getStoredUser() || EMPTY_USER).name || "")
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/profile-edit/index")) {
      setAuthorized(false)
      return
    }
    getMe()
      .then((fresh) => {
        setUser(fresh)
        setDisplayName(fresh.name || "")
      })
      .catch(() => undefined)
  })

  if (!authorized) return null

  const avatarText = user.username.slice(0, 1).toUpperCase() || "观"

  const onSave = async () => {
    const name = displayName.trim()
    if (!name) {
      setError("显示名不能为空")
      return
    }
    setSaving(true)
    setError("")
    try {
      const updated = await updateMe(name)
      setUser(updated)
      showErrorToast("资料已保存")
      setTimeout(() => Taro.navigateBack(), 350)
    } catch (err) {
      setError(getErrorMessage(err, "保存资料失败"))
    } finally {
      setSaving(false)
    }
  }

  return (
    <PageShell fab={false}>
      <View className="gl-card">
        <View className="gl-profile-hero">
          <View className="gl-avatar">{avatarText}</View>
          <View className="gl-profile-main">
            <View className="gl-profile-name">{user.name}</View>
            <View className="gl-profile-username">@{user.username}</View>
          </View>
        </View>
        <View className="gl-field gl-mt-24">
          <Text className="gl-label">显示名</Text>
          <Input
            className="gl-input"
            value={displayName}
            placeholder="请输入显示名"
            placeholderClass="gl-placeholder"
            maxlength={40}
            onInput={(e) => setDisplayName(e.detail.value)}
          />
        </View>
        {error ? <View className="gl-field-error">{error}</View> : null}
        <View className="gl-form-actions">
          <Button className="gl-btn secondary" onClick={() => Taro.navigateBack()} disabled={saving}>取消</Button>
          <Button className="gl-btn" loading={saving} disabled={saving} onClick={onSave}>保存资料</Button>
        </View>
      </View>
    </PageShell>
  )
}
