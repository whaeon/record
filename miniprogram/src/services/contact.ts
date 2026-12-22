import type { ContactMessage } from "../types/api"
import { request } from "../utils/request"

export type ContactCategory = "suggestion" | "bug" | "data" | "other"

export interface ContactInput {
  category: ContactCategory
  contact?: string
  content: string
}

export function submitContactMessage(input: ContactInput): Promise<ContactMessage> {
  return request<ContactMessage>({
    path: "/api/contact/messages",
    method: "POST",
    data: input as unknown as Record<string, unknown>,
    silent: true,
  })
}
