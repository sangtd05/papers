package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPersistenceAcrossReopen(t *testing.T) {
	dsn := testDSN(t)
	user := testUser(t)

	m1, err := NewMulti(dsn)
	if err != nil {
		t.Fatal(err)
	}
	st1, err := m1.ForUser(user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st1.SyncDocs([]DocInput{{Key: "persist/key 1", Filename: "Giấy_tờ.pdf", Mime: "application/pdf", Size: 123, Mtime: 456}}); err != nil {
		t.Fatal(err)
	}
	doc, err := st1.GetDocByKey("persist/key 1", false)
	if err != nil {
		t.Fatal(err)
	}
	thumb := []byte{1, 2, 3, 4, 5}
	if err := st1.SetOCRResult("persist/key 1", OCRUpdate{
		Text:          "Nội dung tiếng Việt\nnhiều dòng",
		Pages:         3,
		Thumb:         thumb,
		ThumbMime:     "image/jpeg",
		SuggestedType: "Giấy tờ",
		SuggestedDate: "2025-12-31",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st1.UpdateMeta(doc.ID, MetaPatch{Tags: ptr([]string{"Một", "Hai"}), Notes: ptr("ghi chú")}); err != nil {
		t.Fatal(err)
	}
	before, err := st1.GetDoc(doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m1.Close(); err != nil {
		t.Fatal(err)
	}

	m2, err := NewMulti(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	st2, err := m2.ForUser(user)
	if err != nil {
		t.Fatal(err)
	}
	after, err := st2.GetDoc(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Key != before.Key || after.Title != before.Title || after.Filename != before.Filename {
		t.Fatalf("basic fields lost: %+v vs %+v", after, before)
	}
	if after.OCRText != "Nội dung tiếng Việt\nnhiều dòng" || after.OCRStatus != "done" || after.OCRPages != 3 {
		t.Fatalf("ocr fields lost: %+v", after)
	}
	if !after.HasThumb || after.Tags[0] != "Một" || after.Tags[1] != "Hai" || after.Notes != "ghi chú" {
		t.Fatalf("meta lost: %+v", after)
	}
	if after.CreatedAt != before.CreatedAt || after.UpdatedAt != before.UpdatedAt || after.ProcessedAt != before.ProcessedAt {
		t.Fatalf("timestamps changed: %d/%d/%d vs %d/%d/%d",
			after.CreatedAt, after.UpdatedAt, after.ProcessedAt,
			before.CreatedAt, before.UpdatedAt, before.ProcessedAt)
	}
	blob, mime, err := st2.GetThumb(after.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != string(thumb) || mime != "image/jpeg" {
		t.Fatalf("thumb lost: %x %q", blob, mime)
	}
	search, err := st2.ListDocs("noi dung tieng viet")
	if err != nil {
		t.Fatal(err)
	}
	if len(search) != 1 || search[0].ID != before.ID {
		t.Fatalf("search after reopen: %+v", search)
	}
}

func TestConcurrentUsers(t *testing.T) {
	m := openTestMulti(t)
	const users = 6
	base := fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano())
	var wg sync.WaitGroup
	errs := make(chan error, users)
	for i := 0; i < users; i++ {
		key := fmt.Sprintf("%s-u%d", base, i)
		wg.Add(1)
		go func(key string, i int) {
			defer wg.Done()
			st, err := m.ForUser(key)
			if err != nil {
				errs <- err
				return
			}
			inputs := make([]DocInput, 0, 20)
			for j := 0; j < 20; j++ {
				inputs = append(inputs, DocInput{
					Key:      fmt.Sprintf("k%02d", j),
					Filename: fmt.Sprintf("file_%d_%d.pdf", i, j),
					Mime:     "application/pdf",
					Size:     int64(100 + j),
					Mtime:    int64(j),
				})
			}
			if _, err := st.SyncDocs(inputs); err != nil {
				errs <- err
				return
			}
			docs, err := st.ListDocs("")
			if err != nil {
				errs <- err
				return
			}
			if len(docs) != 20 {
				errs <- fmt.Errorf("user %s got %d docs", key, len(docs))
				return
			}
			for j := 0; j < 20; j += 5 {
				if err := st.SetOCRResult(fmt.Sprintf("k%02d", j), OCRUpdate{Text: "text", Pages: 1}); err != nil {
					errs <- err
					return
				}
			}
			if _, err := st.UpdateMeta(docs[0].ID, MetaPatch{Tags: ptr([]string{"x"})}); err != nil {
				errs <- err
				return
			}
		}(key, i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestConcurrentSameStore(t *testing.T) {
	m := openTestMulti(t)
	st, err := m.ForUser(testUser(t))
	if err != nil {
		t.Fatal(err)
	}
	inputs := make([]DocInput, 12)
	for i := range inputs {
		inputs[i] = DocInput{Key: fmt.Sprintf("c%02d", i), Filename: fmt.Sprintf("concurrent_%02d.pdf", i), Mime: "application/pdf", Size: int64(i + 1), Mtime: 1}
	}
	docs, err := st.SyncDocs(inputs)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 48)
	for i, d := range docs {
		wg.Add(1)
		go func(d Document, i int) {
			defer wg.Done()
			for j := 0; j < 3; j++ {
				if _, err := st.UpdateMeta(d.ID, MetaPatch{Title: ptr(fmt.Sprintf("title-%d-%d", i, j)), Tags: ptr([]string{fmt.Sprintf("t%d", j)})}); err != nil {
					errs <- err
					return
				}
				if _, err := st.ListDocs("title"); err != nil {
					errs <- err
					return
				}
			}
		}(d, i)
	}
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if err := st.SetOCRResult(fmt.Sprintf("c%02d", i), OCRUpdate{Text: "concurrent text", Pages: 1}); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	docs, err = st.ListDocs("")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != len(inputs) {
		t.Fatalf("got %d docs want %d", len(docs), len(inputs))
	}
	for _, d := range docs {
		if !strings.HasPrefix(d.Title, "title-") {
			t.Fatalf("title not updated: %q", d.Title)
		}
		if d.Tags[0] != "t2" {
			t.Fatalf("tags not from last update: %v", d.Tags)
		}
	}
}

func TestEdgeCases(t *testing.T) {
	m := openTestMulti(t)
	if _, err := m.ForUser("   "); err == nil {
		t.Fatal("empty user key should fail")
	}
	st, err := m.ForUser(testUser(t))
	if err != nil {
		t.Fatal(err)
	}

	docs, err := st.SyncDocs([]DocInput{
		{Key: "", Filename: "empty.pdf"},
		{Key: "dup", Filename: "first_name.pdf", Size: 1, Mtime: 1},
		{Key: "dup", Filename: "second_name.pdf", Size: 2, Mtime: 2},
		{Key: "md", Filename: "no_extension"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 {
		t.Fatalf("want 2 docs, got %d", len(docs))
	}
	var noext Document
	for _, d := range docs {
		if d.Key == "md" {
			noext = d
		}
	}
	if noext.Title != "no extension" {
		t.Fatalf("title from filename without extension: %q", noext.Title)
	}

	inputs := make([]DocInput, 0, 6)
	for i, name := range []string{"a", "b", "c", "d", "e", "f"} {
		inputs = append(inputs, DocInput{Key: "s-" + name, Filename: name + ".pdf", Size: int64(i + 1), Mtime: 1})
	}
	docs, err = st.SyncDocs(inputs)
	if err != nil {
		t.Fatal(err)
	}
	dates := map[string]string{"s-a": "", "s-b": "2024-01-01", "s-c": "2026-05-05", "s-d": "2025-02-02", "s-e": "2025-02-02", "s-f": ""}
	for _, d := range docs {
		if v, ok := dates[d.Key]; ok {
			if _, err := st.UpdateMeta(d.ID, MetaPatch{DocDate: ptr(v)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	all, err := st.ListDocs("")
	if err != nil {
		t.Fatal(err)
	}
	ordered := make([]string, len(all))
	for i, d := range all {
		ordered[i] = d.DocDate
	}
	want := []string{"2026-05-05", "2025-02-02", "2025-02-02", "2024-01-01", "", ""}
	for i := range want {
		if ordered[i] != want[i] {
			t.Fatalf("order = %v, want %v", ordered, want)
		}
	}

	long := strings.Repeat("Hóa đơn số ", 20000)
	if err := st.SetOCRResult("s-a", OCRUpdate{Text: long, Pages: 4}); err != nil {
		t.Fatal(err)
	}
	d, err := st.GetDocByKey("s-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if d.OCRText != strings.TrimSpace(long) {
		t.Fatalf("long text truncated unexpectedly: %d vs %d", len(d.OCRText), len(strings.TrimSpace(long)))
	}
	if d.OCRChars != utf8.RuneCountInString(strings.TrimSpace(long)) {
		t.Fatalf("ocr_chars = %d, want %d", d.OCRChars, utf8.RuneCountInString(strings.TrimSpace(long)))
	}
	if utf8.RuneCountInString(d.Excerpt) > 280 || d.Excerpt == "" {
		t.Fatalf("excerpt length = %d", utf8.RuneCountInString(d.Excerpt))
	}
	meta, err := st.GetDocByKey("s-a", false)
	if err != nil {
		t.Fatal(err)
	}
	if meta.OCRText != "" || d.Excerpt == "" {
		t.Fatalf("meta query should not include full ocr text")
	}

	huge := strings.Repeat("a", 2_100_000)
	if err := st.SetOCRResult("s-b", OCRUpdate{Text: huge, Pages: 1}); err != nil {
		t.Fatal(err)
	}
	d, err = st.GetDocByKey("s-b", true)
	if err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(d.OCRText) != 1_000_000 {
		t.Fatalf("huge text should clip to 1M runes, got %d", utf8.RuneCountInString(d.OCRText))
	}

	many := make([]string, 35)
	for i := range many {
		many[i] = fmt.Sprintf("tag-%02d", i)
	}
	many[0] = strings.Repeat("D", 70)
	var target Document
	for _, doc := range all {
		if doc.Key == "s-c" {
			target = doc
		}
	}
	updated, err := st.UpdateMeta(target.ID, MetaPatch{Tags: ptr(many)})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Tags) != 30 {
		t.Fatalf("tags capped at 30, got %d", len(updated.Tags))
	}
	if utf8.RuneCountInString(updated.Tags[0]) != 64 {
		t.Fatalf("tag clip 64 runes, got %d", utf8.RuneCountInString(updated.Tags[0]))
	}
	if updated.DocDate != "2026-05-05" {
		t.Fatalf("unrequested field changed: %q", updated.DocDate)
	}

	same, err := st.UpdateMeta(target.ID, MetaPatch{})
	if err != nil {
		t.Fatal(err)
	}
	if same.Title != updated.Title || same.UpdatedAt != updated.UpdatedAt {
		t.Fatalf("empty patch changed doc: %+v vs %+v", same, updated)
	}

	if err := st.SetOCRResult("s-c", OCRUpdate{Text: "lần hai", SuggestedType: "Biên lai", SuggestedDate: "2020-01-01"}); err != nil {
		t.Fatal(err)
	}
	kept, err := st.GetDoc(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kept.DocType != "Biên lai" || kept.DocDate != "2026-05-05" {
		t.Fatalf("suggestions should only fill empty fields: type=%q date=%q", kept.DocType, kept.DocDate)
	}
	if err := st.SetOCRResult("s-c", OCRUpdate{Text: "lần ba", SuggestedType: "Hóa đơn", SuggestedDate: "2021-02-02"}); err != nil {
		t.Fatal(err)
	}
	kept, err = st.GetDoc(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kept.DocType != "Biên lai" || kept.DocDate != "2026-05-05" {
		t.Fatalf("existing type/date must not be overwritten: type=%q date=%q", kept.DocType, kept.DocDate)
	}

	if _, ok, err := st.MarkProcessing("missing-key"); !errors.Is(err, ErrNotFound) || ok {
		t.Fatalf("MarkProcessing missing key: ok=%v err=%v", ok, err)
	}
	if _, err := st.GetDoc(999999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetDoc missing: %v", err)
	}
	if _, _, err := st.GetThumb(target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetThumb missing: %v", err)
	}
	if _, err := st.GetDocByKey("missing-key", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetDocByKey missing: %v", err)
	}
}

func TestSyncKeepsSearchIndexFresh(t *testing.T) {
	m := openTestMulti(t)
	st, err := m.ForUser(testUser(t))
	if err != nil {
		t.Fatal(err)
	}
	docs, err := st.SyncDocs([]DocInput{
		{Key: "k1", Filename: "Hóa_đơn_điện.pdf", Mime: "application/pdf", Size: 10, Mtime: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := docs[0].ID
	search := func(q string) []Document {
		t.Helper()
		out, err := st.ListDocs(q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := search("hóa đơn điện"); len(got) != 1 || got[0].ID != id {
		t.Fatalf("new doc should be searchable by filename/title: %+v", got)
	}
	if got := search("hoa don"); len(got) != 1 {
		t.Fatalf("normalized search on new doc: %+v", got)
	}

	if _, err := st.db.Exec(`update documents set search_text=null where doc_key=?`, "k1"); err != nil {
		t.Fatal(err)
	}
	if got := search("hóa đơn điện"); len(got) != 0 {
		t.Fatalf("sanity: null search_text should not match: %+v", got)
	}
	if _, err := st.SyncDocs([]DocInput{
		{Key: "k1", Filename: "Hóa_đơn_điện.pdf", Mime: "application/pdf", Size: 10, Mtime: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if got := search("hóa đơn điện"); len(got) != 1 || got[0].ID != id {
		t.Fatalf("sync should reindex rows with null search_text: %+v", got)
	}

	if _, err := st.UpdateMeta(id, MetaPatch{Title: ptr("Tài liệu A")}); err != nil {
		t.Fatal(err)
	}
	if got := search("tai lieu a"); len(got) != 1 {
		t.Fatalf("new title should be indexed: %+v", got)
	}
	if got := search("hoa don dien"); len(got) != 1 {
		t.Fatalf("filename should still be indexed: %+v", got)
	}

	docs, err = st.SyncDocs([]DocInput{
		{Key: "k1", Filename: "Báo_cáo_tài_chính.pdf", Mime: "application/pdf", Size: 10, Mtime: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].ID != id {
		t.Fatalf("rename should keep doc: %+v", docs)
	}
	if got := search("báo cáo tài chính"); len(got) != 1 || got[0].ID != id {
		t.Fatalf("renamed file should be searchable: %+v", got)
	}
	if got := search("hóa đơn điện"); len(got) != 0 {
		t.Fatalf("old filename should be dropped from index: %+v", got)
	}
	if docs[0].Title != "Tài liệu A" {
		t.Fatalf("rename must keep edited title: %q", docs[0].Title)
	}

	if err := st.SetOCRResult("k1", OCRUpdate{Text: "nội dung đặc biệt", Pages: 1}); err != nil {
		t.Fatal(err)
	}
	if got := search("noi dung dac biet"); len(got) != 1 {
		t.Fatalf("ocr text searchable: %+v", got)
	}
	docs, err = st.SyncDocs([]DocInput{
		{Key: "k1", Filename: "Báo_cáo_tài_chính.pdf", Mime: "application/pdf", Size: 11, Mtime: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if docs[0].OCRStatus != "pending" {
		t.Fatalf("changed file should reset ocr: %+v", docs[0])
	}
	if got := search("noi dung dac biet"); len(got) != 0 {
		t.Fatalf("stale ocr text must leave index: %+v", got)
	}
	if got := search("báo cáo tài chính"); len(got) != 1 {
		t.Fatalf("filename must stay indexed after content change: %+v", got)
	}
	if got := search("tai lieu a"); len(got) != 1 {
		t.Fatalf("metadata must stay indexed after content change: %+v", got)
	}

	docs, err = st.SyncDocs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("empty sync should clear docs: %+v", docs)
	}
	if got := search("báo cáo"); len(got) != 0 {
		t.Fatalf("deleted doc should leave index: %+v", got)
	}
}

func TestLegacyMySQLSchema(t *testing.T) {
	dsn := os.Getenv("PAPERS_TEST_DB")
	if !strings.HasPrefix(dsn, "mysql:") && !strings.HasPrefix(dsn, "mariadb:") {
		t.Skip("mysql only")
	}
	raw, kind, err := OpenRaw(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if kind != dialectMySQL {
		t.Fatal("expected mysql dialect")
	}
	user := testUser(t)
	sum := sha256.Sum256([]byte(user))
	prefix := "u_" + hex.EncodeToString(sum[:8]) + "_"
	legacy := []string{
		`create table if not exists papers_users (
			user_key varchar(191) not null primary key,
			prefix varchar(64) not null unique,
			created_at datetime(6) not null
		) engine=InnoDB default charset=utf8mb4 collate=utf8mb4_unicode_ci`,
		`create table if not exists ` + prefix + `documents (
			id bigint not null auto_increment primary key,
			doc_key varchar(512) not null,
			filename varchar(512) not null default '',
			mime varchar(128) not null default '',
			size_bytes bigint not null default 0,
			mtime bigint not null default 0,
			title varchar(512) not null default '',
			doc_type varchar(128) not null default '',
			correspondent varchar(256) not null default '',
			doc_date varchar(32) not null default '',
			tags json null,
			notes mediumtext null,
			ocr_status varchar(32) not null default 'pending',
			ocr_error varchar(1024) not null default '',
			ocr_text longtext null,
			ocr_norm longtext null,
			search_text longtext null,
			ocr_pages int not null default 0,
			ocr_chars int not null default 0,
			thumb longblob null,
			thumb_mime varchar(100) not null default '',
			processed_at datetime(6) null,
			created_at datetime(6) not null,
			updated_at datetime(6) not null,
			unique key idx_documents_doc_key (doc_key)
		) engine=InnoDB default charset=utf8mb4 collate=utf8mb4_unicode_ci`,
		`insert ignore into papers_users (user_key, prefix, created_at) values (?, ?, utc_timestamp(6))`,
	}
	if _, err := raw.Exec(legacy[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(legacy[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(legacy[2], user, prefix); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(
		`insert into `+prefix+`documents (doc_key, filename, mime, size_bytes, mtime, title, doc_date, tags, ocr_status, ocr_text, ocr_norm, search_text, ocr_pages, ocr_chars, created_at, updated_at, processed_at)
		 values (?, ?, 'application/pdf', 42, 7, 'Hóa đơn cũ', '2024-03-04', '["cũ"]', 'done', 'nội dung cũ', 'noi dung cu', 'hoa don cu noi dung cu', 1, 11, utc_timestamp(6), utc_timestamp(6), utc_timestamp(6))`,
		"legacy-key", "old_invoice.pdf",
	); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(
		`insert into `+prefix+`documents (doc_key, filename, mime, size_bytes, mtime, title, tags, ocr_status, search_text, created_at, updated_at)
		 values (?, ?, 'application/pdf', 9, 3, 'Bản nháp chưa xử lý', '[]', 'pending', null, utc_timestamp(6), utc_timestamp(6))`,
		"legacy-pending", "ban_nhap.pdf",
	); err != nil {
		t.Fatal(err)
	}

	m, err := NewMulti(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	st, err := m.ForUser(user)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := st.GetDocByKey("legacy-key", true)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Hóa đơn cũ" || doc.OCRText != "nội dung cũ" || doc.Tags[0] != "cũ" || doc.DocDate != "2024-03-04" {
		t.Fatalf("legacy row read wrong: %+v", doc)
	}
	if doc.CreatedAt == 0 || doc.ProcessedAt == 0 || !strings.Contains(doc.Excerpt, "nội dung cũ") {
		t.Fatalf("legacy timestamps/excerpt wrong: %+v", doc)
	}
	found, err := st.ListDocs("nội dung cũ")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Key != "legacy-key" {
		t.Fatalf("search legacy row: %+v", found)
	}
	if err := st.SetOCRResult("legacy-key", OCRUpdate{Text: "nội dung mới", Pages: 2, Thumb: []byte{9, 9}, ThumbMime: "image/png"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateMeta(doc.ID, MetaPatch{Notes: ptr("ghi chú mới"), Tags: ptr([]string{"mới"})}); err != nil {
		t.Fatal(err)
	}
	after, err := st.GetDoc(doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.OCRText != "nội dung mới" || after.Notes != "ghi chú mới" || after.Tags[0] != "mới" || !after.HasThumb {
		t.Fatalf("legacy row not writable: %+v", after)
	}

	if _, err := st.SyncDocs([]DocInput{
		{Key: "legacy-key", Filename: "old_invoice.pdf", Mime: "application/pdf", Size: 42, Mtime: 7},
		{Key: "legacy-pending", Filename: "ban_nhap.pdf", Mime: "application/pdf", Size: 9, Mtime: 3},
	}); err != nil {
		t.Fatal(err)
	}
	if found, err := st.ListDocs("ban nhap chua xu ly"); err != nil || len(found) != 1 || found[0].Key != "legacy-pending" {
		t.Fatalf("legacy pending row should be indexed by sync: %v %+v", err, found)
	}
	if found, err := st.ListDocs("nội dung mới"); err != nil || len(found) != 1 || found[0].Key != "legacy-key" {
		t.Fatalf("processed legacy row should keep its index: %v %+v", err, found)
	}
}
