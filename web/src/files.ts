import { useClientService, useSpacesStore } from '@opencloud-eu/web-pkg'
import type { Resource, SpaceResource } from '@opencloud-eu/web-client'
import type { DocFileInfo } from './types'

export const PAPERS_FOLDER = '/Papers'
export const MAX_SCAN_DEPTH = 6
export const SUPPORTED_EXTENSIONS = ['.pdf', '.jpg', '.jpeg', '.png', '.tif', '.tiff', '.webp']
export const ACCEPT_ATTR = '.pdf,.jpg,.jpeg,.png,.tif,.tiff,.webp,application/pdf,image/*'

type ClientService = ReturnType<typeof useClientService>
type SpacesStore = ReturnType<typeof useSpacesStore>

const MIME_BY_EXT: Record<string, string> = {
  '.pdf': 'application/pdf',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.png': 'image/png',
  '.tif': 'image/tiff',
  '.tiff': 'image/tiff',
  '.webp': 'image/webp'
}

export function extOf(filename: string): string {
  const idx = filename.lastIndexOf('.')
  return idx >= 0 ? filename.slice(idx).toLowerCase() : ''
}

export function isSupportedDocument(filename: string): boolean {
  return SUPPORTED_EXTENSIONS.includes(extOf(filename))
}

export function mimeForFilename(filename: string): string {
  return MIME_BY_EXT[extOf(filename)] || 'application/octet-stream'
}

export function papersKey(space: SpaceResource, path: string): string {
  return `${space.id}:${path}`
}

export function pathForKey(key: string): string {
  const idx = key.indexOf(':')
  return idx >= 0 ? key.slice(idx + 1) : key
}

function resourcePath(base: string, resource: Resource): string {
  if (resource.path) return resource.path
  const name = resource.name || resource.id
  return `${base.replace(/\/$/, '')}/${name}`
}

function parseMtime(resource: Resource): number {
  if (resource.mdate) {
    const parsed = Date.parse(resource.mdate)
    if (Number.isFinite(parsed)) return Math.floor(parsed / 1000)
  }
  return 0
}

function errStatus(e: unknown): number | undefined {
  const err = e as { statusCode?: number; response?: { status?: number } }
  return err?.statusCode ?? err?.response?.status
}

export async function getPersonalSpace(client: ClientService, spacesStore: SpacesStore): Promise<SpaceResource> {
  if (!spacesStore.spacesInitialized) {
    await spacesStore.loadSpaces({ graphClient: client.graphAuthenticated })
  }
  let found = spacesStore.spaces.find((s) => s.driveType === 'personal')
  if (!found) {
    await spacesStore.loadSpaces({ graphClient: client.graphAuthenticated })
    found = spacesStore.spaces.find((s) => s.driveType === 'personal')
  }
  if (!found) throw new Error('Personal space is not available')
  return found
}

export async function ensurePapersFolder(space: SpaceResource, client: ClientService): Promise<void> {
  try {
    await client.webdav.listFiles(space, { path: PAPERS_FOLDER }, { depth: 0 })
    return
  } catch (e) {
    if (errStatus(e) !== 404) throw e
  }
  try {
    await client.webdav.createFolder(space, { path: PAPERS_FOLDER, fetchFolder: false })
  } catch (e) {
    const status = errStatus(e)
    if (status !== 405 && status !== 409) throw e
  }
}

export async function scanPaperFiles(space: SpaceResource, client: ClientService): Promise<DocFileInfo[]> {
  const files: DocFileInfo[] = []
  async function walk(path: string, depth: number): Promise<void> {
    if (depth > MAX_SCAN_DEPTH) return
    const result = await client.webdav.listFiles(space, { path }, { depth: 1 })
    for (const child of result.children || []) {
      const childPath = resourcePath(path, child)
      if (child.isFolder) {
        await walk(childPath, depth + 1)
        continue
      }
      const name = child.name || childPath.split('/').pop() || ''
      if (name.startsWith('.') || !isSupportedDocument(name)) continue
      files.push({
        key: papersKey(space, childPath),
        path: childPath,
        name,
        size: Number(child.size) || 0,
        mtime: parseMtime(child),
        mime: mimeForFilename(name)
      })
    }
  }
  await walk(PAPERS_FOLDER, 0)
  files.sort((a, b) => a.path.localeCompare(b.path))
  return files
}

async function toArrayBuffer(value: unknown): Promise<ArrayBuffer> {
  if (value instanceof ArrayBuffer) return value
  if (ArrayBuffer.isView(value)) {
    const view = value as ArrayBufferView
    return view.buffer.slice(view.byteOffset, view.byteOffset + view.byteLength) as ArrayBuffer
  }
  if (value instanceof Blob) return await value.arrayBuffer()
  return new ArrayBuffer(0)
}

export async function readDocBytes(space: SpaceResource, path: string, client: ClientService): Promise<ArrayBuffer> {
  const res = await client.webdav.getFileContents(space, { path }, { responseType: 'arraybuffer' })
  return await toArrayBuffer(res.body)
}

function splitName(filename: string): { base: string; ext: string } {
  const ext = extOf(filename)
  const base = ext ? filename.slice(0, -ext.length) : filename
  return { base, ext }
}

export async function uniqueUploadName(space: SpaceResource, filename: string, client: ClientService): Promise<string> {
  const safeName = filename.replace(/[\\/]/g, '_').trim() || 'document'
  let existing = new Set<string>()
  try {
    const result = await client.webdav.listFiles(space, { path: PAPERS_FOLDER }, { depth: 1 })
    existing = new Set((result.children || []).filter((c) => !c.isFolder).map((c) => (c.name || '').toLowerCase()))
  } catch {
    existing = new Set()
  }
  if (!existing.has(safeName.toLowerCase())) return safeName
  const { base, ext } = splitName(safeName)
  for (let i = 2; i < 1000; i++) {
    const candidate = `${base} (${i})${ext}`
    if (!existing.has(candidate.toLowerCase())) return candidate
  }
  return `${base}-${Date.now()}${ext}`
}

export async function uploadPaperFile(space: SpaceResource, filename: string, bytes: ArrayBuffer, client: ClientService): Promise<string> {
  await ensurePapersFolder(space, client)
  const name = await uniqueUploadName(space, filename, client)
  const path = `${PAPERS_FOLDER}/${name}`
  await client.webdav.putFileContents(space, { path, content: bytes, overwrite: false })
  return path
}
