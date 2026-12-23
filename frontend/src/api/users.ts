import { apiFetch, parseJson } from "@/lib/http"

export type UserRole = "admin" | "user"
export type UserStatus = "active" | "disabled"

export type UserSummary = {
  id: number
  username: string
  name: string
  role: UserRole
  status: UserStatus
  last_login_at: string
  password_changed_at: string
  created_at: string
  membership_plan: string
  membership_active: boolean
  membership_expires_at: string
  membership_expired: boolean
  points_balance: number
}

export type ListUsersParams = {
  q?: string
  role?: string
  status?: string
}

export type CreateUserInput = {
  username: string
  password: string
  name?: string
  role?: UserRole
}

export type UpdateUserInput = {
  name?: string
  role?: UserRole
  status?: UserStatus
}

export async function listUsers(params: ListUsersParams = {}): Promise<UserSummary[]> {
  const query = new URLSearchParams()
  if (params.q?.trim()) query.set("q", params.q.trim())
  if (params.role) query.set("role", params.role)
  if (params.status) query.set("status", params.status)
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/admin/users${suffix}`)
  return parseJson<UserSummary[]>(res)
}

export type CreatedUser = {
  id: number
  username: string
  name: string
  role: UserRole
  status: UserStatus
}

export async function createUser(input: CreateUserInput): Promise<CreatedUser> {
  const res = await apiFetch("/api/admin/users", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<CreatedUser>(res)
}

export async function updateUser(id: number, input: UpdateUserInput): Promise<UserSummary> {
  const res = await apiFetch(`/api/admin/users/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<UserSummary>(res)
}

export async function deleteUser(id: number): Promise<void> {
  const res = await apiFetch(`/api/admin/users/${id}`, { method: "DELETE" })
  await parseJson<{ ok: boolean }>(res)
}

export async function resetUserPassword(id: number, newPassword: string): Promise<void> {
  const res = await apiFetch(`/api/admin/users/${id}/reset-password`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ new_password: newPassword }),
  })
  await parseJson<{ ok: boolean }>(res)
}

export async function getRegistrationConfig(): Promise<{ enabled: boolean }> {
  const res = await apiFetch("/api/admin/registration")
  return parseJson<{ enabled: boolean }>(res)
}

export async function updateRegistrationConfig(enabled: boolean): Promise<{ enabled: boolean }> {
  const res = await apiFetch("/api/admin/registration", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled }),
  })
  return parseJson<{ enabled: boolean }>(res)
}
