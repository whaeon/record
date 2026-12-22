import { Button, Input, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useState } from "react"
import { PageShell } from "../../components/PageShell"
import { changePassword, loginWithPassword } from "../../services/auth"
import { clearSession, getStoredUser } from "../../utils/session"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { ApiError, getErrorMessage } from "../../utils/request"

export default function PasswordPage() {
  const [authorized, setAuthorized] = useState(true)
  const [currentPassword, setCurrentPassword] = useState("")
  const [newPassword, setNewPassword] = useState("")
  const [confirmPassword, setConfirmPassword] = useState("")
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const user = getStoredUser()

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/password/index")) {
      setAuthorized(false)
    }
  })

  if (!authorized) return null

  const onSave = async () => {
    if (newPassword.length < 6) {
      setError("新密码至少 6 位")
      return
    }
    if (newPassword !== confirmPassword) {
      setError("两次输入的新密码不一致")
      return
    }
    setSaving(true)
    setError("")
    try {
      await changePassword(currentPassword, newPassword)
      // Password update bumps token_version and invalidates the old token.
      // Re-login immediately with the new password to keep the user signed in.
      if (user && user.username) {
        try {
          await loginWithPassword(user.username, newPassword)
          showSuccess()
          return
        } catch {
          clearSession()
        }
      }
      Taro.showToast({ title: "密码已更新，请重新登录", icon: "none", duration: 1800 })
      setTimeout(() => Taro.reLaunch({ url: "/pages/login/index" }), 600)
    } catch (err) {
      let message = getErrorMessage(err, "设置密码失败")
      if (err instanceof ApiError) {
        if (err.code === "invalid_current_password") message = "当前密码不正确；微信首次设置密码时可留空"
        else if (err.code === "invalid_params") message = "新密码不能为空"
      }
      setError(message)
    } finally {
      setSaving(false)
    }
  }

  const showSuccess = () => {
    Taro.showToast({ title: "密码已更新", icon: "none" })
    setTimeout(() => Taro.navigateBack(), 500)
  }

  return (
    <PageShell fab={false}>
      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">设置 / 修改登录密码</Text>
        </View>
        <View className="gl-info-text">
          微信一键登录创建的账号可在此设置首次登录密码；已设置过密码的账号需填写当前密码。密码更新后本机自动保持登录。
        </View>
        <View className="gl-field gl-mt-24">
          <Text className="gl-label">当前密码（首次设置可留空）</Text>
          <Input
            className="gl-input"
            password
            value={currentPassword}
            placeholder="请输入当前密码"
            placeholderClass="gl-placeholder"
            maxlength={128}
            onInput={(e) => setCurrentPassword(e.detail.value)}
          />
        </View>
        <View className="gl-field">
          <Text className="gl-label">新密码</Text>
          <Input
            className="gl-input"
            password
            value={newPassword}
            placeholder="至少 6 位"
            placeholderClass="gl-placeholder"
            maxlength={128}
            onInput={(e) => setNewPassword(e.detail.value)}
          />
        </View>
        <View className="gl-field">
          <Text className="gl-label">确认新密码</Text>
          <Input
            className="gl-input"
            password
            value={confirmPassword}
            placeholder="再次输入新密码"
            placeholderClass="gl-placeholder"
            maxlength={128}
            onInput={(e) => setConfirmPassword(e.detail.value)}
          />
        </View>
        {error ? <View className="gl-field-error">{error}</View> : null}
        <View className="gl-action-wrap">
          <Button className="gl-btn" loading={saving} disabled={saving} onClick={onSave}>
            保存密码
          </Button>
        </View>
      </View>
    </PageShell>
  )
}
