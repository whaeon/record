import { apiFetch, parseJson } from "@/lib/http"

export type ContactCategory = "suggestion" | "bug" | "data" | "other"
export type ContactStatus = "new" | "read" | "resolved"

export type ContactMessage = {
  id: number
  user_id: number
  username: string
  name: string
  contact: string
  category: ContactCategory
  content: string
  status: ContactStatus
  admin_note: string
  created_at: string
  updated_at: string
}

export type ListContactMessagesParams = {
  status?: string
  q?: string
  limit?: number
}

export async function listContactMessages(params: ListContactMessagesParams = {}): Promise<ContactMessage[]> {
  const query = new URLSearchParams()
  if (params.status) query.set("status", params.status)
  if (params.q?.trim()) query.set("q", params.q.trim())
  if (params.limit) query.set("limit", String(params.limit))
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/admin/contact/messages${suffix}`)
  return parseJson<ContactMessage[]>(res)
}

export type UpdateContactInput = {
  status?: ContactStatus
  admin_note?: string
}

export async function updateContactMessage(id: number, input: UpdateContactInput): Promise<ContactMessage> {
  const res = await apiFetch(`/api/admin/contact/messages/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<ContactMessage>(res)
}

export async function deleteContactMessage(id: number): Promise<void> {
  const res = await apiFetch(`/api/admin/contact/messages/${id}`, { method: "DELETE" })
  await parseJson<{ ok: boolean }>(res)
}
