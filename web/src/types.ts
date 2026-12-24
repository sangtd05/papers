export interface PaperDocument {
  id: number
  key: string
  filename: string
  mime: string
  size_bytes: number
  mtime: number
  title: string
  doc_type: string
  correspondent: string
  doc_date: string
  tags: string[]
  notes: string
  ocr_status: string
  ocr_error: string
  ocr_pages: number
  ocr_chars: number
  has_thumb: boolean
  excerpt?: string
  ocr_text?: string
  created_at: number
  updated_at: number
  processed_at?: number
}

export interface DocInput {
  key: string
  filename: string
  mime: string
  size: number
  mtime: number
}

export interface MetaPatch {
  title?: string
  doc_type?: string
  correspondent?: string
  doc_date?: string
  tags?: string[]
  notes?: string
}

export interface DocFileInfo {
  key: string
  path: string
  name: string
  size: number
  mtime: number
  mime: string
}

export interface DocumentsResponse {
  documents: PaperDocument[]
}

export interface DocumentResponse {
  document: PaperDocument
}
