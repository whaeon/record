import type { LegalDocument, LegalSummary } from "../types/api"
import { request } from "../utils/request"

export function listLegalDocuments(): Promise<LegalSummary[]> {
  return request<LegalSummary[]>({
    path: "/api/legal/docs",
    method: "GET",
    auth: false,
  })
}

export function getLegalDocument(key: string): Promise<LegalDocument> {
  return request<LegalDocument>({
    path: `/api/legal/docs/${encodeURIComponent(key)}`,
    method: "GET",
    auth: false,
  })
}
