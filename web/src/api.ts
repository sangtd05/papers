import { useClientService } from '@opencloud-eu/web-pkg'
import type { DocInput, DocumentResponse, DocumentsResponse, MetaPatch, PaperDocument } from './types'

export function usePapersApi() {
  const client = useClientService()
  const http = client.httpAuthenticated
  const base = '/papersapi/api'
  return {
    list: async (q = ''): Promise<PaperDocument[]> => {
      const res = await http.get<DocumentsResponse>(`${base}/documents`, { params: q.trim() ? { q: q.trim() } : {} })
      return res.data.documents || []
    },
    sync: async (files: DocInput[]): Promise<PaperDocument[]> => {
      const res = await http.post<DocumentsResponse>(`${base}/sync`, { files })
      return res.data.documents || []
    },
    get: async (id: number): Promise<PaperDocument> => {
      const res = await http.get<DocumentResponse>(`${base}/documents/${id}`)
      return res.data.document
    },
    update: async (id: number, patch: MetaPatch): Promise<PaperDocument> => {
      const res = await http.put<DocumentResponse>(`${base}/documents/${id}`, patch)
      return res.data.document
    },
    thumb: async (id: number, version?: number): Promise<Blob> => {
      const res = await http.get<Blob>(`${base}/documents/${id}/thumb`, {
        params: version ? { v: version } : {},
        responseType: 'blob'
      })
      return res.data
    },
    process: async (key: string, bytes: ArrayBuffer, mime: string): Promise<void> => {
      await http.post(`${base}/documents/process`, bytes, {
        params: { key },
        headers: { 'Content-Type': mime || 'application/octet-stream' }
      })
    },
    scan: async (): Promise<PaperDocument[]> => {
      const res = await http.post<DocumentsResponse>(`${base}/scan`)
      return res.data.documents || []
    },
    reprocess: async (id: number): Promise<void> => {
      await http.post(`${base}/documents/${id}/reprocess`)
    }
  }
}

export function apiError(e: unknown): string {
  const err = e as { response?: { data?: { error?: string } }; message?: string }
  return err?.response?.data?.error || err?.message || String(e)
}
