package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testDSN(t *testing.T) string {
	t.Helper()
	if dsn := os.Getenv("PAPERS_TEST_DB"); dsn != "" {
		return dsn
	}
	return "sqlite://" + filepath.Join(t.TempDir(), "papers.db")
}

func openTestMulti(t *testing.T) *Multi {
	t.Helper()
	dsn := testDSN(t)
	m, err := NewMulti(dsn)
	if err != nil {
		t.Fatalf("NewMulti(%s): %v", dsn, err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func testUser(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano())
}

func ptr[T any](v T) *T { return &v }

func TestMultiIsolation(t *testing.T) {
	m := openTestMulti(t)
	alice, err := m.ForUser(testUser(t) + "-alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := m.ForUser(testUser(t) + "-bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.SyncDocs([]DocInput{{Key: "k1", Filename: "a.pdf", Mime: "application/pdf", Size: 10, Mtime: 1}}); err != nil {
		t.Fatal(err)
	}
	docs, err := bob.ListDocs("")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("bob sees %d docs", len(docs))
	}
}

func TestSameUserSameStore(t *testing.T) {
	m := openTestMulti(t)
	key := testUser(t)
	a, err := m.ForUser(key)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.ForUser(key)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("expected cached store")
	}
}

func TestDocumentLifecycle(t *testing.T) {
	m := openTestMulti(t)
	st, err := m.ForUser(testUser(t))
	if err != nil {
		t.Fatal(err)
	}
	docs, err := st.SyncDocs([]DocInput{
		{Key: "k1", Filename: "Hoa_Don.pdf", Mime: "application/pdf", Size: 100, Mtime: 10},
		{Key: "k2", Filename: "bao_cao.docx", Mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Size: 50, Mtime: 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 {
		t.Fatalf("want 2 docs, got %d", len(docs))
	}
	var d1 Document
	for _, d := range docs {
		if d.Key == "k1" {
			d1 = d
		}
	}
	if d1.Title != "Hoa Don" {
		t.Fatalf("title = %q", d1.Title)
	}
	if d1.OCRStatus != "pending" || d1.HasThumb || d1.CreatedAt == 0 {
		t.Fatalf("unexpected initial doc: %+v", d1)
	}

	found, err := st.ListDocs("hóa đơn")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Key != "k1" {
		t.Fatalf("search pending doc: %+v", found)
	}
	none, err := st.ListDocs("khongtontai")
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("expected no results, got %d", len(none))
	}

	got, err := st.GetDocByKey("k1", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != d1.ID {
		t.Fatalf("id mismatch %d != %d", got.ID, d1.ID)
	}

	proc, ok, err := st.MarkProcessing("k1")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || proc.OCRStatus != "processing" {
		t.Fatalf("first MarkProcessing: ok=%v status=%q", ok, proc.OCRStatus)
	}
	proc, ok, err = st.MarkProcessing("k1")
	if err != nil {
		t.Fatal(err)
	}
	if ok || proc.OCRStatus != "processing" {
		t.Fatalf("second MarkProcessing should be no-op: ok=%v status=%q", ok, proc.OCRStatus)
	}

	thumb := []byte{0x89, 0x50, 0x4e, 0x47, 1, 2, 3}
	ocrText := "Hợp đồng mua bán số 123 ngày 02/01/2026"
	if err := st.SetOCRResult("k1", OCRUpdate{
		Text:          ocrText,
		Pages:         2,
		Thumb:         thumb,
		ThumbMime:     "image/png",
		SuggestedType: "Hợp đồng",
		SuggestedDate: "2026-01-02",
	}); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetDoc(d1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.OCRStatus != "done" || got.OCRPages != 2 || !got.HasThumb {
		t.Fatalf("after OCR: %+v", got)
	}
	if got.DocType != "Hợp đồng" || got.DocDate != "2026-01-02" {
		t.Fatalf("suggestions not applied: type=%q date=%q", got.DocType, got.DocDate)
	}
	if got.OCRText != ocrText || got.OCRText == "" {
		t.Fatalf("ocr text = %q", got.OCRText)
	}
	if got.Excerpt == "" || got.ProcessedAt == 0 {
		t.Fatalf("excerpt=%q processed=%d", got.Excerpt, got.ProcessedAt)
	}
	if got.CreatedAt == 0 || got.UpdatedAt == 0 {
		t.Fatalf("timestamps created=%d updated=%d", got.CreatedAt, got.UpdatedAt)
	}
	if got.CreatedAt > time.Now().Unix()+60 || got.CreatedAt < time.Now().Unix()-3600 {
		t.Fatalf("created_at out of range: %d", got.CreatedAt)
	}

	byText, err := st.ListDocs("hợp đồng 123")
	if err != nil {
		t.Fatal(err)
	}
	if len(byText) != 1 || byText[0].Key != "k1" {
		t.Fatalf("search ocr text: %+v", byText)
	}

	blob, mime, err := st.GetThumb(d1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != string(thumb) || mime != "image/png" {
		t.Fatalf("thumb mismatch: %x %q", blob, mime)
	}

	updated, err := st.UpdateMeta(d1.ID, MetaPatch{
		Title:         ptr("  Hợp đồng thuê nhà  "),
		Tags:          ptr([]string{"Bất động sản", "bất động sản", "Thuê"}),
		Notes:         ptr("Ghi chú quan trọng"),
		Correspondent: ptr("Công ty ABC"),
		DocDate:       ptr("2026-02-03"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "Hợp đồng thuê nhà" || len(updated.Tags) != 2 || updated.Notes != "Ghi chú quan trọng" {
		t.Fatalf("meta update: %+v", updated)
	}
	if updated.DocType != "Hợp đồng" || updated.OCRText != ocrText {
		t.Fatalf("unrelated fields changed: %+v", updated)
	}
	byNote, err := st.ListDocs("ghi chu quan trong")
	if err != nil {
		t.Fatal(err)
	}
	if len(byNote) != 1 || byNote[0].Key != "k1" {
		t.Fatalf("search notes: %+v", byNote)
	}
	byTag, err := st.ListDocs("thuê")
	if err != nil {
		t.Fatal(err)
	}
	if len(byTag) != 1 || byTag[0].Key != "k1" {
		t.Fatalf("search tags: %+v", byTag)
	}

	if _, err := st.UpdateMeta(d1.ID, MetaPatch{DocDate: ptr("03-02-2026")}); err == nil {
		t.Fatal("expected invalid date error")
	}
	if _, err := st.UpdateMeta(9999999, MetaPatch{Title: ptr("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	if err := st.SetOCRFailure("k2", "tesseract failed"); err != nil {
		t.Fatal(err)
	}
	failed, err := st.GetDocByKey("k2", false)
	if err != nil {
		t.Fatal(err)
	}
	if failed.OCRStatus != "error" || failed.OCRError != "tesseract failed" {
		t.Fatalf("failure state: %+v", failed)
	}
	if _, ok, err := st.MarkProcessing("k2"); err != nil || !ok {
		t.Fatalf("reprocess after failure: ok=%v err=%v", ok, err)
	}
	if err := st.SetOCRResult("k2", OCRUpdate{Text: "plain text", Pages: 1}); err != nil {
		t.Fatal(err)
	}
	noThumb, err := st.GetDocByKey("k2", false)
	if err != nil {
		t.Fatal(err)
	}
	if noThumb.HasThumb || noThumb.OCRStatus != "done" {
		t.Fatalf("no-thumb OCR: %+v", noThumb)
	}

	if err := st.SetOCRResult("missing-key", OCRUpdate{Text: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown key, got %v", err)
	}

	changed, err := st.SyncDocs([]DocInput{
		{Key: "k1", Filename: "Hoa_Don.pdf", Mime: "application/pdf", Size: 101, Mtime: 10},
		{Key: "k3", Filename: "new_file.txt", Mime: "text/plain", Size: 5, Mtime: 30},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 2 {
		t.Fatalf("want 2 docs after sync, got %d", len(changed))
	}
	reloaded, err := st.GetDoc(d1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.OCRStatus != "pending" || reloaded.HasThumb || reloaded.OCRText != "" || reloaded.SizeBytes != 101 {
		t.Fatalf("changed file not reset: %+v", reloaded)
	}
	kept, err := st.GetDocByKey("k1", false)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Title != "Hợp đồng thuê nhà" || kept.DocDate != "2026-02-03" {
		t.Fatalf("metadata lost on resync: %+v", kept)
	}

	emptied, err := st.SyncDocs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(emptied) != 0 {
		t.Fatalf("want 0 docs after empty sync, got %d", len(emptied))
	}
}

func TestParseConn(t *testing.T) {
	cases := []struct {
		dsn    string
		driver string
		kind   dialectKind
		ok     bool
	}{
		{"mysql://u:p@localhost:3306/papers", "mysql", dialectMySQL, true},
		{"mariadb://u:p@db:3306/papers", "mysql", dialectMySQL, true},
		{"postgres://u:p@localhost:5432/papers", "pgx", dialectPostgres, true},
		{"postgresql://u:p@localhost/papers?sslmode=disable", "pgx", dialectPostgres, true},
		{"sqlite:///var/lib/papers.db", "sqlite", dialectSQLite, true},
		{"sqlite://./data/papers.db", "sqlite", dialectSQLite, true},
		{"sqlite:/tmp/papers.db", "sqlite", dialectSQLite, true},
		{"sqlite://:memory:", "sqlite", dialectSQLite, true},
		{"sqlite:", "", dialectSQLite, false},
		{"postgres://u:p@localhost:5432", "", dialectPostgres, false},
		{"sqlite3:///tmp/x.db", "sqlite", dialectSQLite, true},
		{"oracle://x/y", "", dialectMySQL, false},
		{"papers.db", "", dialectMySQL, false},
	}
	for _, c := range cases {
		driver, _, kind, err := parseConn(c.dsn)
		if c.ok {
			if err != nil {
				t.Fatalf("%s: unexpected error %v", c.dsn, err)
			}
			if driver != c.driver || kind != c.kind {
				t.Fatalf("%s: driver=%q kind=%d", c.dsn, driver, kind)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s: expected error", c.dsn)
		}
		if kind != c.kind {
			t.Fatalf("%s: kind=%d", c.dsn, kind)
		}
	}
}

func TestNumberedPlaceholders(t *testing.T) {
	q := "update documents set a=?, b=? where id=?"
	want := "update documents set a=$1, b=$2 where id=$3"
	if got := numberedPlaceholders(q); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
