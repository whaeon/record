import { useCallback, useEffect, useState } from "react"
import {
  getCachedIRSchema,
  loadIRSchema,
  resetIRSchemaCache,
  type IRSchema,
} from "@/api/ir"

export function useIRSchema() {
  const [schema, setSchema] = useState<IRSchema | null>(() => getCachedIRSchema())
  const [loading, setLoading] = useState(!getCachedIRSchema())
  const [error, setError] = useState("")

  const load = useCallback(async (force = false) => {
    if (force) resetIRSchemaCache()
    setLoading(true)
    setError("")
    try {
      const next = await loadIRSchema(force)
      setSchema(next)
    } catch (err) {
      setSchema(null)
      setError(err instanceof Error ? err.message : "加载条件字段失败")
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!getCachedIRSchema()) void load()
  }, [load])

  return { schema, loading, error, reload: () => load(true) }
}
