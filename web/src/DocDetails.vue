<template>
  <div class="pp-details-backdrop" @click.self="$emit('close')">
    <aside class="pp-details-drawer" role="dialog" aria-label="Document details">
      <header class="pp-details-head">
        <strong>Document details</strong>
        <button class="pp-icon-btn" title="Close" @click="$emit('close')"><X :size="19" /></button>
      </header>

      <div class="pp-details-body">
        <div v-if="loadError" class="pp-error"><span>{{ loadError }}</span></div>

        <template v-if="doc">
          <div class="pp-details-hero">
            <div class="pp-details-thumb">
              <img v-if="thumbUrl" :src="thumbUrl" alt="">
              <div v-else class="pp-thumb-placeholder" :data-type="typeKey">
                <FileText :size="34" />
                <span>{{ extLabel(doc.filename) }}</span>
              </div>
            </div>
            <div class="pp-details-title">
              <h2>{{ displayTitle }}</h2>
              <p>{{ metaLine }}</p>
              <div class="pp-details-actions">
                <button class="pp-btn primary" type="button" @click="$emit('view', doc)"><Eye :size="16" /> View document</button>
                <button class="pp-btn" type="button" :disabled="reprocessing" @click="reprocess">
                  <Loader2 v-if="reprocessing" :size="15" class="spin" />
                  <RotateCw v-else :size="15" />
                  {{ reprocessing ? 'Processing OCR…' : 'Reprocess OCR' }}
                </button>
              </div>
            </div>
          </div>

          <div class="pp-details-status">
            <span class="pp-badge inline" :class="doc.ocr_status">
              <Loader2 v-if="doc.ocr_status === 'processing' || doc.ocr_status === 'pending'" :size="11" class="spin" />
              {{ statusText }}
            </span>
            <span v-if="doc.ocr_pages">{{ doc.ocr_pages }} {{ doc.ocr_pages === 1 ? 'page' : 'pages' }}</span>
            <span v-if="doc.ocr_chars">{{ doc.ocr_chars.toLocaleString() }} characters</span>
            <span v-if="doc.ocr_status === 'error' && doc.ocr_error" class="pp-ocr-error">{{ doc.ocr_error }}</span>
          </div>

          <form class="pp-edit" @submit.prevent="save">
            <label>Title<input v-model="form.title" type="text" maxlength="512" placeholder="Document title"></label>
            <div class="pp-form-row">
              <label>Document type<input v-model="form.doc_type" type="text" list="pp-doc-types" maxlength="128" placeholder="e.g. Medical"><datalist id="pp-doc-types"><option v-for="t in typeSuggestions" :key="t" :value="t" /></datalist></label>
              <label>Date<input v-model="form.doc_date" type="date"></label>
            </div>
            <label>Correspondent<input v-model="form.correspondent" type="text" maxlength="256" placeholder="Hospital, clinic, issuer…"></label>
            <div class="pp-tags-field">
              <span class="pp-field-label">Tags</span>
              <div class="pp-tags">
                <span v-for="tag in tags" :key="tag" class="pp-tag">
                  {{ tag }}
                  <button type="button" title="Remove tag" @click="removeTag(tag)"><X :size="11" /></button>
                </span>
                <span v-if="!tags.length" class="pp-muted">No tags yet.</span>
              </div>
              <div class="pp-tag-add">
                <input v-model="newTag" type="text" placeholder="Add tag…" aria-label="Add tag" @keydown.enter.prevent="addTag">
                <button class="pp-btn" type="button" :disabled="!newTag.trim()" @click="addTag">Add</button>
              </div>
            </div>
            <label>Notes<textarea v-model="form.notes" rows="3" placeholder="Personal notes about this document…"></textarea></label>
            <div v-if="saveError" class="pp-ocr-error">{{ saveError }}</div>
            <div class="pp-edit-actions">
              <button class="pp-btn" type="button" :disabled="!dirty || saving" @click="resetForm">Reset</button>
              <button class="pp-btn primary" type="submit" :disabled="!dirty || saving">{{ saving ? 'Saving…' : 'Save metadata' }}</button>
            </div>
          </form>

          <section class="pp-meta-section">
            <div class="pp-section-head">
              <h3>OCR text</h3>
              <button v-if="fullOcrText" class="pp-link-btn" type="button" @click="copyText"><Copy :size="14" /> {{ copied ? 'Copied' : 'Copy text' }}</button>
            </div>
            <div v-if="loadingFull" class="pp-ocr-loading"><Loader2 :size="15" class="spin" /> Loading OCR text…</div>
            <pre v-else-if="fullOcrText" class="pp-ocr-text">{{ fullOcrText }}</pre>
            <p v-else-if="doc.ocr_status === 'done'" class="pp-muted">No text was recognized in this document.</p>
            <p v-else-if="doc.ocr_status === 'error'" class="pp-ocr-error">{{ doc.ocr_error || 'OCR failed. Use Reprocess OCR to try again.' }}</p>
            <p v-else class="pp-muted">OCR is still running; extracted text will appear here automatically.</p>
          </section>

          <section class="pp-meta-section">
            <h3>File</h3>
            <dl class="pp-meta-list">
              <dt>Filename</dt><dd>{{ doc.filename || '—' }}</dd>
              <dt>Size</dt><dd>{{ friendlySize(doc.size_bytes) }}</dd>
              <dt>MIME type</dt><dd>{{ doc.mime || '—' }}</dd>
              <dt>Path</dt><dd>{{ fileInfo?.path || pathForKey(doc.key) }}</dd>
              <dt>Updated</dt><dd>{{ formatDateTime(doc.updated_at) }}</dd>
              <dt>OCR finished</dt><dd>{{ doc.processed_at ? formatDateTime(doc.processed_at) : '—' }}</dd>
            </dl>
          </section>
        </template>
      </div>
    </aside>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { Copy, Eye, FileText, Loader2, RotateCw, X } from 'lucide-vue-next'
import { usePapersApi } from './api'
import { pathForKey } from './files'
import type { DocFileInfo, PaperDocument } from './types'

const props = defineProps<{
  doc: PaperDocument
  fileInfo?: DocFileInfo | null
}>()

const emit = defineEmits<{
  close: []
  updated: [doc: PaperDocument]
  view: [doc: PaperDocument]
  reprocess: [doc: PaperDocument]
}>()

const api = usePapersApi()
const typeSuggestions = ['Medical', 'Identity', 'Invoice', 'Receipt', 'Contract', 'Certificate', 'Other']

const loadingFull = ref(false)
const loadError = ref('')
const saving = ref(false)
const saveError = ref('')
const copied = ref(false)
const full = ref<PaperDocument | null>(null)
const thumbUrl = ref('')
const tags = ref<string[]>([])
const newTag = ref('')
const initial = ref('')

const form = reactive({
  title: '',
  doc_type: '',
  correspondent: '',
  doc_date: '',
  notes: ''
})

let copyTimer: number | undefined
let loadedId: number | null = null

const doc = computed(() => props.doc)

const displayTitle = computed(() => {
  if (form.title.trim()) return form.title.trim()
  if (doc.value.title?.trim()) return doc.value.title.trim()
  return (doc.value.filename || '').replace(/\.[^.]+$/, '').replace(/_/g, ' ').trim() || 'Untitled document'
})

const metaLine = computed(() => {
  const parts = [form.doc_type || 'Uncategorized', form.correspondent, form.doc_date].filter(Boolean)
  return parts.join(' · ')
})

const fullOcrText = computed(() => full.value?.ocr_text || doc.value.ocr_text || '')
const reprocessing = computed(() => doc.value.ocr_status === 'pending' || doc.value.ocr_status === 'processing')

const statusText = computed(() => {
  if (doc.value.ocr_status === 'pending') return 'Queued for OCR'
  if (doc.value.ocr_status === 'processing') return 'Running OCR…'
  if (doc.value.ocr_status === 'error') return 'OCR failed'
  return 'OCR complete'
})

const typeKey = computed(() => (form.doc_type || doc.value.doc_type || 'other').toLowerCase().replace(/[^a-z0-9]+/g, '-'))

function snapshot(): string {
  return JSON.stringify({
    title: form.title,
    doc_type: form.doc_type,
    correspondent: form.correspondent,
    doc_date: form.doc_date,
    tags: tags.value,
    notes: form.notes
  })
}

const dirty = computed(() => snapshot() !== initial.value)

function extLabel(filename: string): string {
  const idx = filename.lastIndexOf('.')
  return (idx >= 0 ? filename.slice(idx + 1) : 'FILE').toUpperCase().slice(0, 5)
}

function friendlySize(bytes: number): string {
  if (!bytes || bytes < 1024) return `${bytes || 0} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10240 ? 1 : 0)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function formatDateTime(unix: number): string {
  if (!unix) return '—'
  return new Date(unix * 1000).toLocaleString('en-GB', { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

function resetForm() {
  const source = full.value || props.doc
  form.title = source.title || ''
  form.doc_type = source.doc_type || ''
  form.correspondent = source.correspondent || ''
  form.doc_date = source.doc_date || ''
  form.notes = source.notes || ''
  tags.value = [...(source.tags || [])]
  newTag.value = ''
  saveError.value = ''
  initial.value = snapshot()
}

async function loadFull() {
  loadingFull.value = true
  loadError.value = ''
  try {
    const detail = await api.get(props.doc.id)
    full.value = detail
    if (detail.has_thumb) {
      try {
        const blob = await api.thumb(detail.id, detail.updated_at)
        if (thumbUrl.value) URL.revokeObjectURL(thumbUrl.value)
        thumbUrl.value = URL.createObjectURL(blob)
      } catch {
        // thumbnail optional
      }
    } else if (thumbUrl.value) {
      URL.revokeObjectURL(thumbUrl.value)
      thumbUrl.value = ''
    }
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : String(e)
  } finally {
    loadingFull.value = false
  }
}

function addTag() {
  const value = newTag.value.trim()
  if (!value) return
  if (!tags.value.some((t) => t.toLowerCase() === value.toLowerCase())) tags.value.push(value)
  newTag.value = ''
}

function removeTag(tag: string) {
  tags.value = tags.value.filter((t) => t !== tag)
}

async function save() {
  if (saving.value) return
  saving.value = true
  saveError.value = ''
  try {
    const updated = await api.update(props.doc.id, {
      title: form.title,
      doc_type: form.doc_type,
      correspondent: form.correspondent,
      doc_date: form.doc_date,
      tags: [...tags.value],
      notes: form.notes
    })
    full.value = { ...(full.value || props.doc), ...updated }
    emit('updated', updated)
    resetForm()
  } catch (e) {
    saveError.value = e instanceof Error ? e.message : String(e)
  } finally {
    saving.value = false
  }
}

function reprocess() {
  emit('reprocess', props.doc)
}

async function copyText() {
  try {
    await navigator.clipboard.writeText(fullOcrText.value)
    copied.value = true
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => (copied.value = false), 1800)
  } catch {
    // clipboard unavailable
  }
}

watch(
  () => props.doc.id,
  async () => {
    loadedId = props.doc.id
    clearTimeout(copyTimer)
    copied.value = false
    initial.value = ''
    await loadFull()
    resetForm()
  },
  { immediate: true }
)

watch(
  () => props.doc.updated_at,
  async () => {
    if (loadedId !== props.doc.id) return
    const wasDirty = dirty.value
    await loadFull()
    if (!wasDirty) resetForm()
  }
)

onBeforeUnmount(() => {
  window.clearTimeout(copyTimer)
  if (thumbUrl.value) URL.revokeObjectURL(thumbUrl.value)
})
</script>
