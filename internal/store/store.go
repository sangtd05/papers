package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sangtd05/papers/internal/textnorm"
)

var ErrNotFound = errors.New("not found")

var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

type Multi struct {
	raw    *sql.DB
	kind   dialectKind
	mu     sync.Mutex
	stores map[string]*Store
}

func NewMulti(connStr string) (*Multi, error) {
	raw, kind, err := OpenRaw(connStr)
	if err != nil {
		return nil, err
	}
	if _, err := raw.Exec(userRegistryDDL(kind)); err != nil {
		raw.Close()
		return nil, err
	}
	return &Multi{raw: raw, kind: kind, stores: make(map[string]*Store)}, nil
}

func (m *Multi) ForUser(userKey string) (*Store, error) {
	key := strings.TrimSpace(userKey)
	if key == "" {
		return nil, errors.New("empty user key")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.stores[key]; ok {
		return s, nil
	}
	sum := sha256.Sum256([]byte(key))
	prefix := "u_" + hex.EncodeToString(sum[:8]) + "_"
	if _, err := newPrefixDB(m.raw, "", m.kind).Exec(insertUserSQL(m.kind), key, prefix); err != nil {
		return nil, err
	}
	if err := EnsureUserSchema(m.kind, m.raw, prefix); err != nil {
		return nil, err
	}
	s := &Store{db: newPrefixDB(m.raw, prefix, m.kind), kind: m.kind}
	m.stores[key] = s
	return s, nil
}

func (m *Multi) Close() error {
	return m.raw.Close()
}

type Store struct {
	db   *prefixDB
	kind dialectKind
	mu   sync.Mutex
}

type Document struct {
	ID            int64    `json:"id"`
	Key           string   `json:"key"`
	Filename      string   `json:"filename"`
	Mime          string   `json:"mime"`
	SizeBytes     int64    `json:"size_bytes"`
	Mtime         int64    `json:"mtime"`
	Title         string   `json:"title"`
	DocType       string   `json:"doc_type"`
	Correspondent string   `json:"correspondent"`
	DocDate       string   `json:"doc_date"`
	Tags          []string `json:"tags"`
	Notes         string   `json:"notes"`
	OCRStatus     string   `json:"ocr_status"`
	OCRError      string   `json:"ocr_error"`
	OCRPages      int      `json:"ocr_pages"`
	OCRChars      int      `json:"ocr_chars"`
	HasThumb      bool     `json:"has_thumb"`
	Excerpt       string   `json:"excerpt,omitempty"`
	OCRText       string   `json:"ocr_text,omitempty"`
	CreatedAt     int64    `json:"created_at"`
	UpdatedAt     int64    `json:"updated_at"`
	ProcessedAt   int64    `json:"processed_at,omitempty"`
}

type DocInput struct {
	Key      string `json:"key"`
	Filename string `json:"filename"`
	Mime     string `json:"mime"`
	Size     int64  `json:"size"`
	Mtime    int64  `json:"mtime"`
}

type MetaPatch struct {
	Title         *string   `json:"title"`
	DocType       *string   `json:"doc_type"`
	Correspondent *string   `json:"correspondent"`
	DocDate       *string   `json:"doc_date"`
	Tags          *[]string `json:"tags"`
	Notes         *string   `json:"notes"`
}

type OCRUpdate struct {
	Text          string
	Pages         int
	Thumb         []byte
	ThumbMime     string
	SuggestedType string
	SuggestedDate string
}

type DocumentUpdate struct {
	Title         string
	Filename      string
	DocType       string
	Correspondent string
	DocDate       string
	Tags          []string
	Notes         string
	OCRText       string
}

func metaCols(kind dialectKind) string {
	return `d.id, d.doc_key, d.filename, d.mime, d.size_bytes, d.mtime, d.title, d.doc_type,
d.correspondent, d.doc_date, d.tags, d.notes, d.ocr_status, d.ocr_error, d.ocr_pages, d.ocr_chars,
` + kind.thumbHasExpr("d.thumb") + `,
coalesce(substr(d.ocr_text, 1, 600), ''), ` + kind.epochExpr("d.created_at") + `, ` + kind.epochExpr("d.updated_at") + `,
coalesce(` + kind.epochExpr("d.processed_at") + `, 0)`
}

func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

func cleanTags(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]struct{}{}
	for _, raw := range in {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		t = clip(t, 64)
		k := strings.ToLower(t)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, t)
		if len(out) >= 30 {
			break
		}
	}
	return out
}

func titleFromFilename(filename string) string {
	name := filename
	if i := strings.LastIndex(name, "."); i > 0 {
		name = name[:i]
	}
	name = strings.ReplaceAll(name, "_", " ")
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return filename
	}
	return clip(name, 512)
}

func tagsJSON(tags []string) string {
	b, _ := json.Marshal(cleanTags(tags))
	return string(b)
}

func parseTags(raw sql.NullString) []string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw.String), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func excerptFrom(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return clip(s, 280)
}

func buildSearchText(u DocumentUpdate) string {
	notes := strings.Join(strings.Fields(u.Notes), " ")
	parts := []string{
		u.Title, u.Filename, u.DocType, u.Correspondent, u.DocDate,
		strings.Join(u.Tags, " "), notes, u.OCRText,
	}
	return textnorm.Normalize(strings.Join(parts, " "))
}

func scanMeta(scanner interface{ Scan(...any) error }) (Document, error) {
	var d Document
	var tags, notes, excerpt sql.NullString
	var hasThumb int
	err := scanner.Scan(
		&d.ID, &d.Key, &d.Filename, &d.Mime, &d.SizeBytes, &d.Mtime, &d.Title, &d.DocType,
		&d.Correspondent, &d.DocDate, &tags, &notes, &d.OCRStatus, &d.OCRError, &d.OCRPages, &d.OCRChars,
		&hasThumb, &excerpt, &d.CreatedAt, &d.UpdatedAt, &d.ProcessedAt,
	)
	if err != nil {
		return d, err
	}
	d.Tags = parseTags(tags)
	d.Notes = notes.String
	d.HasThumb = hasThumb != 0
	d.Excerpt = excerptFrom(excerpt.String)
	return d, nil
}

func scanFull(scanner interface{ Scan(...any) error }) (Document, error) {
	var d Document
	var tags, notes, excerpt, ocr sql.NullString
	var hasThumb int
	err := scanner.Scan(
		&d.ID, &d.Key, &d.Filename, &d.Mime, &d.SizeBytes, &d.Mtime, &d.Title, &d.DocType,
		&d.Correspondent, &d.DocDate, &tags, &notes, &d.OCRStatus, &d.OCRError, &d.OCRPages, &d.OCRChars,
		&hasThumb, &excerpt, &d.CreatedAt, &d.UpdatedAt, &d.ProcessedAt, &ocr,
	)
	if err != nil {
		return d, err
	}
	d.Tags = parseTags(tags)
	d.Notes = notes.String
	d.HasThumb = hasThumb != 0
	d.Excerpt = excerptFrom(excerpt.String)
	d.OCRText = ocr.String
	return d, nil
}

func (s *Store) ListDocs(query string) ([]Document, error) {
	terms := strings.Fields(textnorm.Normalize(query))
	sqlq := `select ` + metaCols(s.kind) + ` from documents d`
	args := []any{}
	if len(terms) > 0 {
		conds := make([]string, 0, len(terms))
		for _, term := range terms {
			conds = append(conds, `d.search_text like ?`)
			args = append(args, "%"+term+"%")
		}
		sqlq += ` where ` + strings.Join(conds, ` and `)
	} else {
		sqlq += ` order by case when d.doc_date = '' then 1 else 0 end, d.doc_date desc, d.updated_at desc, d.id desc`
	}
	rows, err := s.db.Query(sqlq, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Document{}
	for rows.Next() {
		d, err := scanMeta(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetDoc(id int64) (Document, error) {
	d, err := scanFull(s.db.QueryRow(`select `+metaCols(s.kind)+`, coalesce(d.ocr_text, '') from documents d where d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

func (s *Store) GetDocByKey(key string, full bool) (Document, error) {
	var d Document
	var err error
	if full {
		d, err = scanFull(s.db.QueryRow(`select `+metaCols(s.kind)+`, coalesce(d.ocr_text, '') from documents d where d.doc_key = ?`, key))
	} else {
		d, err = scanMeta(s.db.QueryRow(`select `+metaCols(s.kind)+` from documents d where d.doc_key = ?`, key))
	}
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

func (s *Store) SyncDocs(inputs []DocInput) ([]Document, error) {
	s.mu.Lock()
	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	fail := func(err error) ([]Document, error) {
		_ = tx.Rollback()
		s.mu.Unlock()
		return nil, err
	}
	type state struct {
		size     int64
		mtime    int64
		filename string
		noSearch int
	}
	existing := map[string]state{}
	rows, err := tx.Query(`select doc_key, size_bytes, mtime, filename, case when search_text is null then 1 else 0 end from documents`)
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var k string
		var st state
		if err := rows.Scan(&k, &st.size, &st.mtime, &st.filename, &st.noSearch); err != nil {
			rows.Close()
			return fail(err)
		}
		existing[k] = st
	}
	rows.Close()
	wanted := map[string]struct{}{}
	for _, in := range inputs {
		key := strings.TrimSpace(in.Key)
		if key == "" {
			continue
		}
		if len(wanted) >= 5000 {
			break
		}
		if _, dup := wanted[key]; dup {
			continue
		}
		wanted[key] = struct{}{}
		filename := clip(strings.TrimSpace(in.Filename), 512)
		mime := clip(strings.TrimSpace(in.Mime), 128)
		old, exists := existing[key]
		changed := !exists || old.size != in.Size || old.mtime != in.Mtime
		if !exists {
			title := titleFromFilename(filename)
			search := buildSearchText(DocumentUpdate{Title: title, Filename: filename})
			_, err = tx.Exec(
				`insert into documents (doc_key, filename, mime, size_bytes, mtime, title, tags, ocr_status, search_text, created_at, updated_at)
				 values (?, ?, ?, ?, ?, ?, '[]', 'pending', ?, utc_timestamp(6), utc_timestamp(6))`,
				key, filename, mime, in.Size, in.Mtime, title, search,
			)
		} else if changed {
			_, err = tx.Exec(
				`update documents set filename=?, mime=?, size_bytes=?, mtime=?, ocr_status='pending', ocr_error='',
				 ocr_text=null, ocr_norm=null, search_text=null, ocr_pages=0, ocr_chars=0, thumb=null, thumb_mime='',
				 processed_at=null, updated_at=utc_timestamp(6) where doc_key=?`,
				filename, mime, in.Size, in.Mtime, key,
			)
			if err == nil {
				err = refreshSearchTx(tx, key)
			}
		} else {
			_, err = tx.Exec(`update documents set filename=?, mime=? where doc_key=?`, filename, mime, key)
			if err == nil && (old.filename != filename || old.noSearch != 0) {
				err = refreshSearchTx(tx, key)
			}
		}
		if err != nil {
			return fail(err)
		}
	}
	for key := range existing {
		if _, ok := wanted[key]; ok {
			continue
		}
		if _, err := tx.Exec(`delete from documents where doc_key=?`, key); err != nil {
			return fail(err)
		}
	}
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.mu.Unlock()
	return s.ListDocs("")
}

func refreshSearchTx(tx *prefixTx, key string) error {
	var u DocumentUpdate
	var tags, notes sql.NullString
	err := tx.QueryRow(
		`select title, filename, doc_type, correspondent, doc_date, tags, notes, coalesce(ocr_text, '') from documents where doc_key=?`,
		key,
	).Scan(&u.Title, &u.Filename, &u.DocType, &u.Correspondent, &u.DocDate, &tags, &notes, &u.OCRText)
	if err != nil {
		return err
	}
	u.Tags = parseTags(tags)
	u.Notes = notes.String
	_, err = tx.Exec(`update documents set search_text=? where doc_key=?`, buildSearchText(u), key)
	return err
}

func (s *Store) UpdateMeta(id int64, patch MetaPatch) (Document, error) {
	s.mu.Lock()
	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return Document{}, err
	}
	fail := func(err error) (Document, error) {
		_ = tx.Rollback()
		s.mu.Unlock()
		return Document{}, err
	}
	var key string
	if err := tx.QueryRow(`select doc_key from documents where id=?`, id).Scan(&key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fail(ErrNotFound)
		}
		return fail(err)
	}
	sets := []string{}
	args := []any{}
	if patch.Title != nil {
		sets = append(sets, "title=?")
		args = append(args, clip(strings.TrimSpace(*patch.Title), 512))
	}
	if patch.DocType != nil {
		sets = append(sets, "doc_type=?")
		args = append(args, clip(strings.TrimSpace(*patch.DocType), 128))
	}
	if patch.Correspondent != nil {
		sets = append(sets, "correspondent=?")
		args = append(args, clip(strings.TrimSpace(*patch.Correspondent), 256))
	}
	if patch.DocDate != nil {
		v := strings.TrimSpace(*patch.DocDate)
		if v != "" && !dateRe.MatchString(v) {
			return fail(errors.New("doc_date must be YYYY-MM-DD"))
		}
		sets = append(sets, "doc_date=?")
		args = append(args, v)
	}
	if patch.Tags != nil {
		sets = append(sets, "tags=?")
		args = append(args, tagsJSON(*patch.Tags))
	}
	if patch.Notes != nil {
		sets = append(sets, "notes=?")
		args = append(args, clip(strings.TrimSpace(*patch.Notes), 50000))
	}
	if len(sets) > 0 {
		sets = append(sets, "updated_at=utc_timestamp(6)")
		args = append(args, id)
		if _, err := tx.Exec(`update documents set `+strings.Join(sets, ", ")+` where id=?`, args...); err != nil {
			return fail(err)
		}
		if err := refreshSearchTx(tx, key); err != nil {
			return fail(err)
		}
	}
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return Document{}, err
	}
	s.mu.Unlock()
	return s.GetDoc(id)
}

func (s *Store) MarkProcessing(key string) (Document, bool, error) {
	s.mu.Lock()
	res, err := s.db.Exec(
		`update documents set ocr_status='processing', ocr_error='', updated_at=utc_timestamp(6)
		 where doc_key=? and ocr_status <> 'processing'`, key,
	)
	if err != nil {
		s.mu.Unlock()
		return Document{}, false, err
	}
	n, _ := res.RowsAffected()
	s.mu.Unlock()
	d, err := s.GetDocByKey(key, false)
	if err != nil {
		return d, false, err
	}
	return d, n > 0, nil
}

func (s *Store) SetOCRResult(key string, upd OCRUpdate) error {
	text := strings.TrimSpace(upd.Text)
	if len(text) > 2_000_000 {
		text = clip(text, 1_000_000)
	}
	s.mu.Lock()
	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	fail := func(err error) error {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	hasThumb := len(upd.Thumb) > 0
	thumbMime := clip(upd.ThumbMime, 100)
	if !hasThumb {
		thumbMime = ""
	}
	sets := []string{
		`ocr_text=?, ocr_norm=?, ocr_pages=?, ocr_chars=?, ocr_status='done', ocr_error='',
		 processed_at=utc_timestamp(6), updated_at=utc_timestamp(6),
		 doc_type=case when doc_type='' then ? else doc_type end,
		 doc_date=case when doc_date='' then ? else doc_date end`,
	}
	args := []any{
		text, textnorm.Normalize(text), upd.Pages, utf8.RuneCountInString(text),
		clip(strings.TrimSpace(upd.SuggestedType), 128), clip(strings.TrimSpace(upd.SuggestedDate), 32),
	}
	if hasThumb {
		sets = append(sets, `thumb=?, thumb_mime=?`)
		args = append(args, upd.Thumb, thumbMime)
	}
	args = append(args, key)
	res, err := tx.Exec(`update documents set `+strings.Join(sets, ", ")+` where doc_key=?`, args...)
	if err != nil {
		return fail(err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		if err := tx.QueryRow(`select count(*) from documents where doc_key=?`, key).Scan(&exists); err != nil {
			return fail(err)
		}
		if exists == 0 {
			return fail(ErrNotFound)
		}
	}
	if err := refreshSearchTx(tx, key); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	return nil
}

func (s *Store) SetOCRFailure(key string, msg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`update documents set ocr_status='error', ocr_error=?, processed_at=null, updated_at=utc_timestamp(6) where doc_key=?`,
		clip(strings.TrimSpace(msg), 1000), key,
	)
	return err
}

func (s *Store) GetThumb(id int64) ([]byte, string, error) {
	var data []byte
	var mime string
	err := s.db.QueryRow(`select thumb, thumb_mime from documents where id=?`, id).Scan(&data, &mime)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", ErrNotFound
	}
	return data, mime, nil
}

func newID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		now := time.Now().UnixNano()
		for i := range buf {
			buf[i] = byte(now >> (i * 4))
		}
	}
	return hex.EncodeToString(buf)
}
