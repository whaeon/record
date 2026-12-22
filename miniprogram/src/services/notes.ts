import type { ReviewNote } from "../types/api"
import { request } from "../utils/request"

export function listNotes(): Promise<ReviewNote[]> {
  return request<ReviewNote[]>({ path: "/api/notes" })
}

export function getNote(date: string): Promise<ReviewNote> {
  return request<ReviewNote>({ path: `/api/notes/${encodeURIComponent(date)}` })
}

export function saveNote(date: string, content: string): Promise<ReviewNote> {
  return request<ReviewNote>({
    path: `/api/notes/${encodeURIComponent(date)}`,
    method: "PUT",
    data: { content },
  })
}
