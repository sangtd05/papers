<template>
  <div
    class="papers-app"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent
    @dragleave.prevent="onDragLeave"
    @drop.prevent="onDrop"
  >
    <div class="pp-body">
      <aside
        class="pp-sidebar"
        :class="{ open: sidebarOpen, resizing: resizingSidebar }"
        :style="{ '--side-w': `${sidebarWidth}px` }"
        aria-label="Papers library navigation"
      >
        <div class="pp-side-brand">
          <div class="brand-text"><strong>Papers</strong><span>Document library</span></div>
        </div>
        <div class="pp-side-scroll">
          <div class="pp-side-caption">Library</div>
          <nav class="pp-side-nav">
            <button class="pp-side-row" :class="{ active: shelf === 'all' }" @click="chooseShelf('all')">
              <Files :size="17" />
              <span class="pp-side-label">All documents</span>
              <span class="pp-side-count">{{ counts.all }}</span>
            </button>
            <button class="pp-side-row" :class="{ active: shelf === 'processing' }" @click="chooseShelf('processing')">
              <Loader2 v-if="counts.processing > 0" :size="17" class="spin" />
              <Clock3 v-else :size="17" />
              <span class="pp-side-label">Processing</span>
              <span class="pp-side-count">{{ counts.processing }}</span>
            </button>
            <button class="pp-side-row" :class="{ active: shelf === 'failed' }" @click="chooseShelf('failed')">
              <TriangleAlert :size="17" />
              <span class="pp-side-label">OCR failed</span>
              <span class="pp-side-count">{{ counts.failed }}</span>
            </button>
          </nav>
          <template v-if="facetGroups.length">
            <div class="pp-side-caption">Filter</div>
            <section v-for="group in facetGroups" :key="group.key" class="pp-side-group">
              <button
                class="pp-group-head"
                :aria-expanded="openGroups[group.key]"
                @click="openGroups[group.key] = !openGroups[group.key]"
              >
                <component :is="group.icon" :size="16" />
                <span>{{ group.label }}</span>
                <span class="pp-group-count">{{ group.entries.length }}</span>
                <ChevronDown :size="15" class="pp-group-chevron" :class="{ closed: !openGroups[group.key] }" />
              </button>
              <div v-show="openGroups[group.key]" class="pp-group-items">
                <button
                  v-for="entry in group.entries"
                  :key="entry.name"
                  class="pp-side-row sub"
                  :class="{ active: filters[group.key].toLowerCase() === entry.name.toLowerCase() }"
                  :title="entry.name"
                  @click="toggleFacet(group.key, entry.name)"
                >
                  <span class="pp-facet-dot" />
                  <span class="pp-side-label">{{ entry.name }}</span>
                  <span class="pp-side-count">{{ entry.count }}</span>
                </button>
              </div>
            </section>
          </template>
        </div>
        <div class="pp-side-footer">
          <button class="pp-btn primary wide" :disabled="uploading" @click="pickFiles">
            <Upload :size="16" /> Upload documents
          </button>
          <button class="pp-btn wide" :disabled="loading || uploading" @click="scanLibrary">
            <RefreshCw :size="16" :class="{ spin: loading }" /> Scan library
          </button>
        </div>
        <div
          class="pp-side-resizer"
          role="separator"
          aria-orientation="vertical"
          title="Drag to resize · double click to reset"
          @pointerdown="startResize"
          @dblclick="resetSidebarWidth"
        />
      </aside>
      <div v-if="sidebarOpen" class="pp-side-backdrop" @click="sidebarOpen = false" />

      <main class="pp-main">
        <div class="pp-toolbar">
          <button class="pp-sidebar-toggle" title="Library navigation" aria-label="Library navigation" @click="sidebarOpen = !sidebarOpen">
            <PanelLeft :size="20" />
          </button>
          <div class="pp-toolbar-right">
            <div class="pp-search">
              <Search :size="16" />
              <input v-model="query" type="search" placeholder="Search title, OCR text, tags, correspondent…" aria-label="Search documents">
              <Loader2 v-if="searchLoading" :size="15" class="spin" />
            </div>
            <select v-model="sortMode" class="pp-select" aria-label="Sort documents">
              <option value="recent">Recently updated</option>
              <option value="date">Document date</option>
              <option value="title">Title A–Z</option>
              <option value="type">Document type</option>
              <option value="size">File size</option>
            </select>
            <div class="pp-view-toggle" role="group" aria-label="Document view">
              <button :class="{ active: viewMode === 'grid' }" title="Grid view" @click="viewMode = 'grid'"><LayoutGrid :size="17" /></button>
              <button :class="{ active: viewMode === 'list' }" title="List view" @click="viewMode = 'list'"><List :size="17" /></button>
            </div>
            <button v-if="hasActiveFilter" class="pp-link-btn" @click="clearFilters">Clear filters</button>
          </div>
        </div>

        <div v-if="error" class="pp-error">
          <span>{{ error }}</span>
          <button title="Dismiss" @click="error = ''"><X :size="16" /></button>
        </div>

        <div v-if="uploading || counts.processing > 0" class="pp-status">
          <Loader2 :size="16" class="spin" />
          <span v-if="uploading">Uploading {{ uploadName }}…</span>
          <span v-else>Running OCR on {{ counts.processing }} document{{ counts.processing === 1 ? '' : 's' }}…</span>
        </div>

        <div class="pp-scroll">
          <div v-if="loading && !allDocs.length" class="pp-state">
            <Loader2 :size="26" class="spin" />
            <strong>Loading documents…</strong>
          </div>
          <div v-else-if="!allDocs.length" class="pp-state">
            <FileText :size="46" />
            <strong>Your Papers library is empty</strong>
            <span>Upload scanned PDFs or images here, or put them in the /Papers folder in OpenCloud Files. Text will be extracted automatically.</span>
            <button class="pp-btn primary" @click="pickFiles"><Upload :size="16" /> Upload documents</button>
          </div>
          <div v-else-if="!visibleDocs.length" class="pp-state">
            <Search :size="40" />
            <strong>{{ searchLoading ? 'Searching…' : 'No documents match' }}</strong>
            <span>Try another search term or clear the current filters.</span>
            <button class="pp-btn" @click="clearFilters">Clear search and filters</button>
          </div>
          <template v-else>
            <h2 class="pp-heading">{{ viewHeading }} <span>{{ visibleDocs.length }}</span></h2>

            <div v-if="viewMode === 'grid'" class="pp-grid">
              <article
                v-for="doc in pagedDocs"
                :key="doc.id"
                class="pp-card"
                :class="{ selected: selectedId === doc.id }"
                tabindex="0"
                @click="openDetails(doc)"
                @keydown.enter="openDetails(doc)"
              >
                <div class="pp-thumb">
                  <img v-if="thumbUrls[doc.id]" :src="thumbUrls[doc.id]" alt="" loading="lazy">
                  <div v-else class="pp-thumb-placeholder" :data-type="typeKey(doc)">
                    <FileText :size="30" />
                    <span>{{ extLabel(doc.filename) }}</span>
                  </div>
                  <span v-if="doc.ocr_status !== 'done'" class="pp-badge" :class="doc.ocr_status">
                    <Loader2 v-if="doc.ocr_status === 'processing' || doc.ocr_status === 'pending'" :size="11" class="spin" />
                    {{ statusLabel(doc) }}
                  </span>
                </div>
                <div class="pp-card-info">
                  <strong class="pp-card-title">{{ displayTitle(doc) }}</strong>
                  <span class="pp-card-sub">{{ subtitle(doc) }}</span>
                  <div v-if="doc.tags.length" class="pp-card-tags">
                    <span v-for="tag in doc.tags.slice(0, 2)" :key="tag" class="pp-tag">{{ tag }}</span>
                    <span v-if="doc.tags.length > 2" class="pp-tag more">+{{ doc.tags.length - 2 }}</span>
                  </div>
                </div>
              </article>
            </div>

            <div v-else class="pp-list">
              <article
                v-for="doc in pagedDocs"
                :key="doc.id"
                class="pp-row"
                :class="{ selected: selectedId === doc.id }"
                tabindex="0"
                @click="openDetails(doc)"
                @keydown.enter="openDetails(doc)"
              >
                <div class="pp-row-thumb">
                  <img v-if="thumbUrls[doc.id]" :src="thumbUrls[doc.id]" alt="" loading="lazy">
                  <div v-else class="pp-thumb-placeholder" :data-type="typeKey(doc)">
                    <FileText :size="21" />
                  </div>
                </div>
                <div class="pp-row-main">
                  <strong>{{ displayTitle(doc) }}</strong>
                  <span>{{ subtitle(doc) }}</span>
                  <div v-if="doc.tags.length" class="pp-card-tags">
                    <span v-for="tag in doc.tags.slice(0, 3)" :key="tag" class="pp-tag">{{ tag }}</span>
                    <span v-if="doc.tags.length > 3" class="pp-tag more">+{{ doc.tags.length - 3 }}</span>
                  </div>
                </div>
                <div class="pp-row-side">
                  <span v-if="doc.ocr_status !== 'done'" class="pp-badge inline" :class="doc.ocr_status">
                    <Loader2 v-if="doc.ocr_status === 'processing' || doc.ocr_status === 'pending'" :size="11" class="spin" />
                    {{ statusLabel(doc) }}
                  </span>
                  <span class="pp-row-size">{{ friendlySize(doc.size_bytes) }}</span>
                </div>
              </article>
            </div>

            <div v-if="visibleDocs.length" class="pp-pagination">
              <button class="pp-btn" :disabled="page === 1" @click="page--">Previous</button>
              <span>Page {{ page }} / {{ totalPages }} · {{ pageStart }}–{{ pageEnd }} of {{ visibleDocs.length }} documents</span>
              <button class="pp-btn" :disabled="page === totalPages" @click="page++">Next</button>
            </div>
          </template>
        </div>
      </main>
    </div>

    <DocDetails
      v-if="selectedDoc"
      :doc="selectedDoc"
      :file-info="fileInfoForSelected"
      @close="selectedId = null"
      @updated="onDocUpdated"
      @view="openViewer"
      @reprocess="reprocessDoc"
    />

    <div v-if="viewer.open" class="pp-viewer-backdrop" @click.self="closeViewer">
      <div class="pp-viewer" role="dialog" aria-label="Document preview">
        <header class="pp-viewer-head">
          <strong>{{ viewer.doc ? displayTitle(viewer.doc) : 'Document' }}</strong>
          <div class="pp-viewer-actions">
            <a v-if="viewer.url" class="pp-btn" :href="viewer.url" :download="viewer.doc?.filename || 'document'"><Download :size="15" /> Download</a>
            <button class="pp-icon-btn" title="Close" @click="closeViewer"><X :size="20" /></button>
          </div>
        </header>
        <div class="pp-viewer-body">
          <div v-if="viewer.loading" class="pp-state"><Loader2 :size="26" class="spin" /><strong>Opening document…</strong></div>
          <div v-else-if="viewer.error" class="pp-state"><TriangleAlert :size="34" /><strong>{{ viewer.error }}</strong></div>
          <img v-else-if="viewer.mime.startsWith('image/')" :src="viewer.url" :alt="viewer.doc?.filename || 'Document'">
          <iframe v-else-if="viewer.mime === 'application/pdf'" :src="viewer.url" title="PDF preview" />
          <div v-else class="pp-state"><FileText :size="38" /><strong>Preview is not available for this file type</strong><a v-if="viewer.url" class="pp-btn primary" :href="viewer.url" :download="viewer.doc?.filename || 'document'"><Download :size="16" /> Download</a></div>
        </div>
      </div>
    </div>

    <div v-if="dragActive" class="pp-drop-overlay">
      <div><Upload :size="40" /><strong>Drop files to upload to /Papers</strong><span>PDF and scanned images are processed automatically</span></div>
    </div>

    <input ref="fileInputEl" class="pp-file-input" type="file" multiple :accept="ACCEPT_ATTR" @change="onFilesPicked">
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useClientService, useSpacesStore } from '@opencloud-eu/web-pkg'
import type { SpaceResource } from '@opencloud-eu/web-client'
import {
  Building2, CalendarDays, ChevronDown, Clock3, Download, FileText, Files, LayoutGrid, List,
  Loader2, PanelLeft, RefreshCw, Search, Tag, TriangleAlert, Upload, X
} from 'lucide-vue-next'
import DocDetails from './DocDetails.vue'
import { apiError, usePapersApi } from './api'
import {
  ACCEPT_ATTR, mimeForFilename, PAPERS_FOLDER, papersKey, pathForKey, ensurePapersFolder, getPersonalSpace,
  isSupportedDocument, readDocBytes, scanPaperFiles, uploadPaperFile
} from './files'
import type { DocFileInfo, DocInput, PaperDocument } from './types'

type FacetKey = 'type' | 'correspondent' | 'tag' | 'year'
const clientService = useClientService()
const spacesStore = useSpacesStore()
const api = usePapersApi()

const space = ref<SpaceResource | null>(null)
const allDocs = ref<PaperDocument[]>([])
const filesByKey = ref<Map<string, DocFileInfo>>(new Map())
const searchResults = ref<PaperDocument[] | null>(null)
const searchLoading = ref(false)
const loading = ref(false)
const uploading = ref(false)
const uploadName = ref('')
const error = ref('')
const query = ref('')
const sortMode = ref('recent')
const viewMode = ref<'grid' | 'list'>('grid')
const shelf = ref<'all' | 'processing' | 'failed'>('all')
const filters = reactive<Record<FacetKey, string>>({ type: '', correspondent: '', tag: '', year: '' })
const PAGE_SIZE = 24
const INITIAL_SCAN_KEY = 'papers.initialScanDone'
const LAST_SCAN_KEY = 'papers.lastScanAt'
const SCAN_INTERVAL_MS = 24 * 60 * 60 * 1000
let scanRunning = false
const page = ref(1)
const openGroups = reactive<Record<FacetKey, boolean>>({ type: false, correspondent: false, tag: false, year: false })
const sidebarOpen = ref(false)
const sidebarWidth = ref(readSidebarWidth())
const resizingSidebar = ref(false)
const thumbUrls = ref<Record<number, string>>({})
const thumbVersions: Record<number, number> = {}
const selectedId = ref<number | null>(null)
const viewer = reactive<{ open: boolean; doc: PaperDocument | null; url: string; mime: string; loading: boolean; error: string }>({
  open: false, doc: null, url: '', mime: '', loading: false, error: ''
})
const dragActive = ref(false)
const fileInputEl = ref<HTMLInputElement | null>(null)

let dragDepth = 0
let resizeStartX = 0
let resizeStartWidth = 0
let tickTimer: number | undefined
let searchTimer: number | undefined
let tickBusy = false
let searchSeq = 0
const skippedKeys = new Set<string>()
const thumbInFlight = new Set<number>()

const selectedDoc = computed(() => (selectedId.value === null ? null : allDocs.value.find((d) => d.id === selectedId.value) || null))
const fileInfoForSelected = computed(() => (selectedDoc.value ? filesByKey.value.get(selectedDoc.value.key) || null : null))

const counts = computed(() => ({
  all: allDocs.value.length,
  processing: allDocs.value.filter((d) => d.ocr_status === 'pending' || d.ocr_status === 'processing').length,
  failed: allDocs.value.filter((d) => d.ocr_status === 'error').length
}))

function facetEntries(list: PaperDocument[], valuesOf: (doc: PaperDocument) => string[]): Array<{ name: string; count: number }> {
  const counts = new Map<string, { name: string; count: number }>()
  for (const doc of list) {
    const seen = new Set<string>()
    for (const raw of valuesOf(doc) || []) {
      const value = String(raw || '').trim()
      if (!value) continue
      const key = value.toLowerCase()
      if (seen.has(key)) continue
      seen.add(key)
      const entry = counts.get(key) || { name: value, count: 0 }
      entry.count++
      counts.set(key, entry)
    }
  }
  return [...counts.values()].sort((a, b) => b.count - a.count || a.name.localeCompare(b.name))
}

const facetGroups = computed(() => [
  { key: 'type' as FacetKey, label: 'Document types', icon: FileText, entries: facetEntries(allDocs.value, (d) => [d.doc_type?.trim() || 'Uncategorized']) },
  { key: 'correspondent' as FacetKey, label: 'Correspondents', icon: Building2, entries: facetEntries(allDocs.value, (d) => (d.correspondent ? [d.correspondent] : [])) },
  { key: 'tag' as FacetKey, label: 'Tags', icon: Tag, entries: facetEntries(allDocs.value, (d) => d.tags || []) },
  { key: 'year' as FacetKey, label: 'Years', icon: CalendarDays, entries: facetEntries(allDocs.value, (d) => (d.doc_date ? [d.doc_date.slice(0, 4)] : [])) }
].filter((group) => group.entries.length))

const hasActiveFilter = computed(() => !!(query.value.trim() || filters.type || filters.correspondent || filters.tag || filters.year || shelf.value !== 'all'))

function matchesShelf(doc: PaperDocument): boolean {
  if (shelf.value === 'processing') return doc.ocr_status === 'pending' || doc.ocr_status === 'processing'
  if (shelf.value === 'failed') return doc.ocr_status === 'error'
  return true
}

function facetValueMatches(value: string, filter: string): boolean {
  return value.toLowerCase() === filter.toLowerCase()
}

function matchesFilters(doc: PaperDocument): boolean {
  if (filters.type && !facetValueMatches(doc.doc_type?.trim() || 'Uncategorized', filters.type)) return false
  if (filters.correspondent && !facetValueMatches(doc.correspondent || '', filters.correspondent)) return false
  if (filters.tag && !(doc.tags || []).some((t) => facetValueMatches(t, filters.tag))) return false
  if (filters.year && !(doc.doc_date || '').startsWith(filters.year)) return false
  return true
}

const visibleDocs = computed(() => {
  const base = query.value.trim() ? (searchResults.value || []) : allDocs.value
  const list = base.filter((doc) => matchesShelf(doc) && matchesFilters(doc))
  return [...list].sort((a, b) => {
    switch (sortMode.value) {
      case 'date':
        return (b.doc_date || '').localeCompare(a.doc_date || '') || b.updated_at - a.updated_at
      case 'title':
        return displayTitle(a).localeCompare(displayTitle(b))
      case 'type':
        return (a.doc_type || 'Uncategorized').localeCompare(b.doc_type || 'Uncategorized') || displayTitle(a).localeCompare(displayTitle(b))
      case 'size':
        return b.size_bytes - a.size_bytes
      default:
        return b.updated_at - a.updated_at || b.id - a.id
    }
  })
})

const viewHeading = computed(() => {
  if (query.value.trim()) return 'Search results'
  if (shelf.value === 'processing') return 'Processing'
  if (shelf.value === 'failed') return 'OCR failed'
  return 'All documents'
})

const totalPages = computed(() => Math.max(1, Math.ceil(visibleDocs.value.length / PAGE_SIZE)))
const pagedDocs = computed(() => {
  const current = Math.min(page.value, totalPages.value)
  const start = (current - 1) * PAGE_SIZE
  return visibleDocs.value.slice(start, start + PAGE_SIZE)
})
const pageStart = computed(() => (visibleDocs.value.length ? (Math.min(page.value, totalPages.value) - 1) * PAGE_SIZE + 1 : 0))
const pageEnd = computed(() => Math.min(visibleDocs.value.length, Math.min(page.value, totalPages.value) * PAGE_SIZE))

watch(totalPages, (count) => {
  if (page.value > count) page.value = count
})

watch(
  () => [query.value, sortMode.value, shelf.value, filters.type, filters.correspondent, filters.tag, filters.year],
  () => {
    page.value = 1
  }
)

watch(
  pagedDocs,
  (docs) => {
    for (const doc of docs) void loadThumb(doc)
  },
  { immediate: true }
)

function displayTitle(doc: PaperDocument): string {
  if (doc.title?.trim()) return doc.title.trim()
  const base = (doc.filename || '').replace(/\.[^.]+$/, '').replace(/_/g, ' ').trim()
  return base || 'Untitled document'
}

function extLabel(filename: string): string {
  const idx = filename.lastIndexOf('.')
  return (idx >= 0 ? filename.slice(idx + 1) : 'FILE').toUpperCase().slice(0, 5)
}

function typeKey(doc: PaperDocument): string {
  return (doc.doc_type || 'other').toLowerCase().replace(/[^a-z0-9]+/g, '-')
}

function displayDate(value: string): string {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return value
  const [y, m, d] = value.split('-').map(Number)
  const date = new Date(y, m - 1, d)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleDateString('en-GB', { day: '2-digit', month: 'short', year: 'numeric' })
}

function subtitle(doc: PaperDocument): string {
  const parts = [doc.doc_type || 'Uncategorized', doc.correspondent, doc.doc_date ? displayDate(doc.doc_date) : ''].filter(Boolean)
  return parts.join(' · ')
}

function statusLabel(doc: PaperDocument): string {
  if (doc.ocr_status === 'pending') return 'Queued'
  if (doc.ocr_status === 'processing') return 'OCR…'
  if (doc.ocr_status === 'error') return 'OCR failed'
  return 'Ready'
}

function friendlySize(bytes: number): string {
  if (!bytes || bytes < 1024) return `${bytes || 0} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10240 ? 1 : 0)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function readSidebarWidth(): number {
  try {
    const saved = Number(window.localStorage.getItem('ocpapers.sidebarWidth'))
    if (Number.isFinite(saved) && saved >= 200 && saved <= 460) return saved
  } catch {
    // storage unavailable
  }
  return 262
}

function saveSidebarWidth() {
  try {
    window.localStorage.setItem('ocpapers.sidebarWidth', String(Math.round(sidebarWidth.value)))
  } catch {
    // storage unavailable
  }
}

function onResizeMove(e: PointerEvent) {
  if (!resizingSidebar.value) return
  sidebarWidth.value = Math.min(460, Math.max(200, resizeStartWidth + e.clientX - resizeStartX))
}

function stopResize() {
  if (!resizingSidebar.value) return
  resizingSidebar.value = false
  window.removeEventListener('pointermove', onResizeMove)
  window.removeEventListener('pointerup', stopResize)
  window.removeEventListener('pointercancel', stopResize)
  document.body.style.userSelect = ''
  saveSidebarWidth()
}

function startResize(e: PointerEvent) {
  if (e.button !== 0) return
  resizingSidebar.value = true
  resizeStartX = e.clientX
  resizeStartWidth = sidebarWidth.value
  window.addEventListener('pointermove', onResizeMove)
  window.addEventListener('pointerup', stopResize)
  window.addEventListener('pointercancel', stopResize)
  document.body.style.userSelect = 'none'
  e.preventDefault()
}

function resetSidebarWidth() {
  sidebarWidth.value = 262
  saveSidebarWidth()
}

function chooseShelf(next: 'all' | 'processing' | 'failed') {
  shelf.value = next
  sidebarOpen.value = false
}

function toggleFacet(key: FacetKey, name: string) {
  filters[key] = filters[key].toLowerCase() === name.toLowerCase() ? '' : name
  sidebarOpen.value = false
}

function clearFilters() {
  query.value = ''
  searchResults.value = null
  filters.type = ''
  filters.correspondent = ''
  filters.tag = ''
  filters.year = ''
  shelf.value = 'all'
}

async function loadThumb(doc: PaperDocument) {
  const version = doc.updated_at
  if (!doc.has_thumb || (thumbUrls.value[doc.id] && thumbVersions[doc.id] === version) || thumbInFlight.has(doc.id)) return
  thumbInFlight.add(doc.id)
  try {
    const blob = await api.thumb(doc.id, version)
    thumbVersions[doc.id] = version
    const old = thumbUrls.value[doc.id]
    if (old) URL.revokeObjectURL(old)
    thumbUrls.value = { ...thumbUrls.value, [doc.id]: URL.createObjectURL(blob) }
  } catch {
  } finally {
    thumbInFlight.delete(doc.id)
  }
}

function adoptDocs(next: PaperDocument[]) {
  allDocs.value = next
  const ids = new Set(next.map((d) => d.id))
  for (const [id, url] of Object.entries(thumbUrls.value)) {
    if (!ids.has(Number(id))) {
      URL.revokeObjectURL(url)
      const map = { ...thumbUrls.value }
      delete map[Number(id)]
      delete thumbVersions[Number(id)]
      thumbUrls.value = map
    }
  }
  if (selectedId.value !== null && !ids.has(selectedId.value)) selectedId.value = null
  if (searchResults.value !== null) {
    const byId = new Map(next.map((d) => [d.id, d]))
    searchResults.value = searchResults.value.map((d) => byId.get(d.id)).filter(Boolean) as PaperDocument[]
  }
}

async function runSearch() {
  const q = query.value.trim()
  const seq = ++searchSeq
  if (!q) {
    searchLoading.value = false
    searchResults.value = null
    return
  }
  searchLoading.value = true
  try {
    const docs = await api.list(q)
    if (seq === searchSeq) searchResults.value = docs
  } catch (e) {
    if (seq === searchSeq) error.value = apiError(e)
  } finally {
    if (seq === searchSeq) searchLoading.value = false
  }
}

watch(query, (value) => {
  window.clearTimeout(searchTimer)
  if (!value.trim()) {
    searchSeq++
    searchLoading.value = false
    searchResults.value = null
    return
  }
  searchLoading.value = true
  searchTimer = window.setTimeout((): void => {
    void runSearch()
  }, 350)
})

async function syncLibrary(): Promise<PaperDocument[]> {
  if (!space.value) return []
  await ensurePapersFolder(space.value, clientService)
  const files = await scanPaperFiles(space.value, clientService)
  filesByKey.value = new Map(files.map((f) => [f.key, f]))
  const docs = await api.sync(files.map((f) => ({ key: f.key, filename: f.name, mime: f.mime, size: f.size, mtime: f.mtime })))
  adoptDocs(docs)
  return docs
}

async function reloadDocuments(report = false): Promise<boolean> {
  try {
    const docs = await api.list('')
    adoptDocs(docs)
    if (query.value.trim()) await runSearch()
    return true
  } catch (e) {
    if (report) error.value = apiError(e)
    return false
  }
}

async function refreshAll() {
  if (!space.value) return
  loading.value = true
  error.value = ''
  try {
    const loaded = await reloadDocuments(true)
    if (loaded && !allDocs.value.length && !initialScanDone()) {
      await syncLibrary()
      markScanDone()
    }
    if (query.value.trim()) await runSearch()
    loading.value = false
    void tick()
    if (dailyScanDue()) void runDailyScan()
  } catch (e) {
    loading.value = false
    error.value = apiError(e)
  }
}

async function scanLibrary() {
  if (!space.value) return
  loading.value = true
  error.value = ''
  try {
    await syncLibrary()
    markScanDone()
    if (query.value.trim()) await runSearch()
    loading.value = false
    void tick()
  } catch (e) {
    loading.value = false
    error.value = apiError(e)
  }
}

function markScanDone(): void {
  try {
    localStorage.setItem(INITIAL_SCAN_KEY, '1')
    localStorage.setItem(LAST_SCAN_KEY, String(Date.now()))
  } catch {
  }
}

function dailyScanDue(): boolean {
  try {
    const raw = localStorage.getItem(LAST_SCAN_KEY)
    if (!raw) {
      localStorage.setItem(LAST_SCAN_KEY, String(Date.now()))
      return false
    }
    const last = Number(raw)
    return Number.isFinite(last) && Date.now() - last >= SCAN_INTERVAL_MS
  } catch {
    return false
  }
}

async function runDailyScan(): Promise<void> {
  if (scanRunning || !space.value) return
  scanRunning = true
  try {
    await syncLibrary()
    markScanDone()
    if (query.value.trim()) await runSearch()
    void tick()
  } catch {
  } finally {
    scanRunning = false
  }
}

function initialScanDone(): boolean {
  try {
    return localStorage.getItem(INITIAL_SCAN_KEY) === '1'
  } catch {
    return true
  }
}

async function tick() {
  if (tickBusy || !space.value) return
  if (dailyScanDue()) void runDailyScan()
  tickBusy = true
  try {
    const pending = allDocs.value.find((d) => d.ocr_status === 'pending' && !skippedKeys.has(d.key) && filesByKey.value.has(d.key))
    if (pending) {
      const info = filesByKey.value.get(pending.key)!
      try {
        const bytes = await readDocBytes(space.value, info.path, clientService)
        await api.process(pending.key, bytes, info.mime)
        await reloadDocuments()
      } catch (e) {
        skippedKeys.add(pending.key)
        const idx = allDocs.value.findIndex((d) => d.id === pending.id)
        if (idx >= 0) allDocs.value[idx] = { ...allDocs.value[idx], ocr_status: 'error', ocr_error: apiError(e) }
      }
      return
    }
    if (allDocs.value.some((d) => d.ocr_status === 'processing')) await reloadDocuments()
  } finally {
    tickBusy = false
  }
}

function pickFiles() {
  fileInputEl.value?.click()
}

function onFilesPicked(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  if (files.length) void uploadFiles(files)
}

function onDragEnter(event: DragEvent) {
  if (!event.dataTransfer?.types?.includes('Files')) return
  dragDepth++
  dragActive.value = true
}

function onDragLeave() {
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dragActive.value = false
}

function onDrop(event: DragEvent) {
  dragDepth = 0
  dragActive.value = false
  const files = Array.from(event.dataTransfer?.files || [])
  if (files.length) void uploadFiles(files)
}

async function uploadFiles(inputFiles: File[]) {
  const supported = inputFiles.filter((f) => isSupportedDocument(f.name))
  if (!supported.length) {
    error.value = 'Only PDF and image files are supported (PDF, JPG, PNG, TIFF, WebP).'
    return
  }
  if (!space.value) return
  uploading.value = true
  error.value = ''
  try {
    const synced: DocInput[] = []
    for (const file of supported) {
      uploadName.value = file.name
      const bytes = await file.arrayBuffer()
      const path = await uploadPaperFile(space.value, file.name, bytes, clientService)
      const name = path.split('/').pop() || file.name
      const key = papersKey(space.value, path)
      const mtime = Math.floor(Date.now() / 1000)
      synced.push({ key, filename: name, mime: mimeForFilename(name), size: bytes.byteLength, mtime })
      filesByKey.value = new Map(filesByKey.value).set(key, {
        key, path, name, size: bytes.byteLength, mtime, mime: mimeForFilename(name)
      })
    }
    const docs = await api.sync(synced)
    adoptDocs(docs)
    void tick()
  } catch (e) {
    error.value = apiError(e)
  } finally {
    uploading.value = false
    uploadName.value = ''
  }
}

function openDetails(doc: PaperDocument) {
  selectedId.value = doc.id
}

function onDocUpdated(doc: PaperDocument) {
  const idx = allDocs.value.findIndex((d) => d.id === doc.id)
  if (idx >= 0) allDocs.value[idx] = { ...allDocs.value[idx], ...doc }
  if (query.value.trim()) void runSearch()
}

async function reprocessDoc(doc: PaperDocument) {
  if (!space.value) return
  const info = filesByKey.value.get(doc.key) || docFileInfo(doc)
  try {
    skippedKeys.delete(doc.key)
    const bytes = await readDocBytes(space.value, info.path, clientService)
    await api.process(doc.key, bytes, info.mime)
    const idx = allDocs.value.findIndex((d) => d.id === doc.id)
    if (idx >= 0) allDocs.value[idx] = { ...allDocs.value[idx], ocr_status: 'processing', ocr_error: '' }
    void tick()
  } catch (e) {
    error.value = apiError(e)
  }
}

function docFileInfo(doc: PaperDocument): DocFileInfo {
  const keyPath = pathForKey(doc.key)
  const path = keyPath.startsWith('/') ? keyPath : `${PAPERS_FOLDER}/${doc.filename}`
  return {
    key: doc.key,
    path,
    name: doc.filename,
    size: doc.size_bytes,
    mtime: doc.mtime,
    mime: doc.mime || mimeForFilename(doc.filename)
  }
}

async function openViewer(doc: PaperDocument) {
  if (!space.value) return
  const info = filesByKey.value.get(doc.key) || docFileInfo(doc)
  if (viewer.url) URL.revokeObjectURL(viewer.url)
  viewer.open = true
  viewer.doc = doc
  viewer.url = ''
  viewer.mime = doc.mime || info.mime
  viewer.loading = true
  viewer.error = ''
  try {
    const bytes = await readDocBytes(space.value, info.path, clientService)
    const mime = viewer.mime || 'application/octet-stream'
    viewer.url = URL.createObjectURL(new Blob([bytes], { type: mime }))
  } catch (e) {
    viewer.error = apiError(e)
  } finally {
    viewer.loading = false
  }
}

function closeViewer() {
  if (viewer.url) URL.revokeObjectURL(viewer.url)
  viewer.open = false
  viewer.url = ''
  viewer.doc = null
  viewer.error = ''
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  if (viewer.open) closeViewer()
  else if (selectedId.value !== null) selectedId.value = null
}

onMounted(async () => {
  try {
    space.value = await getPersonalSpace(clientService, spacesStore)
    await refreshAll()
  } catch (e) {
    error.value = apiError(e)
  }
  window.addEventListener('keydown', onKeydown)
  tickTimer = window.setInterval((): void => {
    void tick()
  }, 2000)
})

onBeforeUnmount(() => {
  window.clearInterval(tickTimer)
  window.clearTimeout(searchTimer)
  window.removeEventListener('keydown', onKeydown)
  stopResize()
  for (const url of Object.values(thumbUrls.value)) URL.revokeObjectURL(url)
  if (viewer.url) URL.revokeObjectURL(viewer.url)
})
</script>
