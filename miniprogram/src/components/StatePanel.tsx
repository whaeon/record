import { View } from "@tarojs/components"

interface LoadingProps {
  title: string
  desc?: string
}

export function LoadingPanel({ title, desc }: LoadingProps) {
  return (
    <View className="gl-card">
      <View className="gl-state">
        <View className="gl-state-title">{title}</View>
        {desc ? <View className="gl-state-desc">{desc}</View> : null}
        <View className="gl-loading-bar">
          <View className="gl-loading-bar-inner" />
        </View>
      </View>
    </View>
  )
}

interface ErrorProps {
  title: string
  desc: string
  onRetry: () => void
  retryLabel?: string
}

export function ErrorPanel({ title, desc, onRetry, retryLabel = "重新加载" }: ErrorProps) {
  return (
    <View className="gl-card">
      <View className="gl-state">
        <View className="gl-state-title">{title}</View>
        <View className="gl-state-desc">{desc}</View>
        <View className="gl-state-action" onClick={onRetry}>{retryLabel}</View>
      </View>
    </View>
  )
}

interface EmptyProps {
  title: string
  desc?: string
  actionLabel?: string
  onAction?: () => void
}

export function EmptyPanel({ title, desc, actionLabel, onAction }: EmptyProps) {
  return (
    <View className="gl-card">
      <View className="gl-state">
        <View className="gl-state-title">{title}</View>
        {desc ? <View className="gl-state-desc">{desc}</View> : null}
        {actionLabel && onAction ? (
          <View className="gl-state-action" onClick={onAction}>{actionLabel}</View>
        ) : null}
      </View>
    </View>
  )
}
