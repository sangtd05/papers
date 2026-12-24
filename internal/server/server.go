package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sangtd05/papers/internal/ocr"
	"github.com/sangtd05/papers/internal/store"
)

type Server struct {
	Addr         string
	Base         string
	Multi        *store.Multi
	OCR          *ocr.Extractor
	MaxUpload    int64
	FilesRoot    string
	ScanInterval time.Duration
	sem          chan struct{}
}

func New(addr, base string, multi *store.Multi, extractor *ocr.Extractor, maxUpload int64) *Server {
	if maxUpload <= 0 {
		maxUpload = 100 << 20
	}
	return &Server{
		Addr:         addr,
		Base:         base,
		Multi:        multi,
		OCR:          extractor,
		MaxUpload:    maxUpload,
		ScanInterval: 24 * time.Hour,
		sem:          make(chan struct{}, 2),
	}
}

type storeContextKey struct{}
type userContextKey struct{}

func (s *Server) attachStore(r *http.Request, userKey string) (*http.Request, error) {
	st, err := s.Multi.ForUser(userKey)
	if err != nil {
		return nil, err
	}
	ctx := context.WithValue(r.Context(), storeContextKey{}, st)
	ctx = context.WithValue(ctx, userContextKey{}, userKey)
	return r.WithContext(ctx), nil
}

func requestUser(r *http.Request) string {
	v, _ := r.Context().Value(userContextKey{}).(string)
	return v
}

func (s *Server) store(r *http.Request) *store.Store {
	st, _ := r.Context().Value(storeContextKey{}).(*store.Store)
	if st == nil {
		panic("missing user store")
	}
	return st
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 12<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return errors.New("empty body")
	}
	return json.Unmarshal(body, dst)
}

func (s *Server) Start() error {
	if s.FilesRoot != "" {
		go s.scanLoop()
	}
	log.Printf("papers backend listening on %s", s.Addr)
	return http.ListenAndServe(s.Addr, s.Handler())
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	wrapUser := func(fn http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			key := strings.TrimSpace(r.Header.Get("X-Remote-User"))
			if key == "" {
				http.Error(w, "missing user", http.StatusUnauthorized)
				return
			}
			req, err := s.attachStore(r, key)
			if err != nil {
				log.Printf("open user store: %s", err)
				http.Error(w, "storage unavailable", http.StatusInternalServerError)
				return
			}
			fn(w, req)
		}
	}
	mux.HandleFunc("/api/documents", wrapUser(s.handleDocuments))
	mux.HandleFunc("/api/documents/process", wrapUser(s.handleProcess))
	mux.HandleFunc("/api/documents/{id}", wrapUser(s.handleDocument))
	mux.HandleFunc("/api/documents/{id}/thumb", wrapUser(s.handleThumb))
	mux.HandleFunc("/api/documents/{id}/reprocess", wrapUser(s.handleReprocess))
	mux.HandleFunc("/api/scan", wrapUser(s.handleScan))
	mux.HandleFunc("/api/sync", wrapUser(s.handleSync))

	base := strings.TrimRight(s.Base, "/")
	if base == "" {
		return mux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == base || strings.HasPrefix(r.URL.Path, base+"/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, base)
			if r2.URL.Path == "" {
				r2.URL.Path = "/"
			}
			mux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func parseID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (s *Server) handleDocuments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st := s.store(r)
	docs, err := st.ListDocs(r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Files []store.DocInput `json:"files"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body.Files) > 10000 {
		writeError(w, http.StatusBadRequest, "too many files")
		return
	}
	docs, err := s.store(r).SyncDocs(body.Files)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (s *Server) handleDocument(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	st := s.store(r)
	switch r.Method {
	case http.MethodGet:
		doc, err := st.GetDoc(id)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "document not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"document": doc})
	case http.MethodPut:
		var patch store.MetaPatch
		if err := readJSON(r, &patch); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		doc, err := st.UpdateMeta(id, patch)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "document not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"document": doc})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	data, mime, err := s.store(r).GetThumb(id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "thumbnail not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) startOCR(st *store.Store, key, filename, mime string, data []byte) (store.Document, bool, error) {
	current, started, err := st.MarkProcessing(key)
	if err != nil || (!started && current.OCRStatus == "processing") {
		return current, started, err
	}
	if filename == "" {
		filename = current.Filename
	}
	if mime == "" {
		mime = strings.TrimSpace(current.Mime)
	}
	go func() {
		s.sem <- struct{}{}
		defer func() { <-s.sem }()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		defer cancel()
		result, err := s.OCR.Process(ctx, filename, mime, data)
		if err != nil {
			log.Printf("ocr failed for %s: %s", filename, err)
			_ = st.SetOCRFailure(key, err.Error())
			return
		}
		err = st.SetOCRResult(key, store.OCRUpdate{
			Text:          result.Text,
			Pages:         result.Pages,
			Thumb:         result.Thumb,
			ThumbMime:     result.ThumbMime,
			SuggestedType: result.SuggestedType,
			SuggestedDate: result.SuggestedDate,
		})
		if err != nil {
			log.Printf("save ocr result failed for %s: %s", filename, err)
			_ = st.SetOCRFailure(key, err.Error())
		}
	}()
	return current, started, nil
}

func (s *Server) handleProcess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "key required")
		return
	}
	st := s.store(r)
	_, err := st.GetDocByKey(key, false)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "document not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.MaxUpload)
	data, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "file too large or unreadable")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "empty file")
		return
	}
	current, started, err := s.startOCR(st, key, "", strings.TrimSpace(r.Header.Get("Content-Type")), data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !started && current.OCRStatus == "processing" {
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "processing", "key": key})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "processing", "key": key})
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.FilesRoot == "" {
		docs, err := s.store(r).ListDocs("")
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
		return
	}
	docs, err := s.scanUser(requestUser(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (s *Server) handleReprocess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid document id")
		return
	}
	if s.FilesRoot == "" {
		writeError(w, http.StatusBadRequest, "files root not configured")
		return
	}
	st := s.store(r)
	doc, err := st.GetDoc(id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "document not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	localPath, err := s.localPath(requestUser(r), doc.Key)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "document file not found")
		return
	}
	_, _, err = s.startOCR(st, doc.Key, doc.Filename, doc.Mime, data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "processing", "id": id})
}
