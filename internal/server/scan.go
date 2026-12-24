package server

import (
	"io/fs"
	"log"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sangtd05/papers/internal/store"
)

var scanExts = map[string]bool{
	".pdf":  true,
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".tif":  true,
	".tiff": true,
	".webp": true,
}

func (s *Server) scanLoop() {
	s.scanAll()
	interval := s.ScanInterval
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		s.scanAll()
	}
}

func (s *Server) scanAll() {
	entries, err := os.ReadDir(s.FilesRoot)
	if err != nil {
		log.Printf("scan root: %s", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if _, err := s.scanUser(entry.Name()); err != nil {
			log.Printf("scan user %s: %s", entry.Name(), err)
		}
	}
}

func (s *Server) localPath(userKey, key string) (string, error) {
	p := key
	if i := strings.Index(p, ":"); i >= 0 {
		p = p[i+1:]
	}
	clean := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(p, "/")))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) || !strings.HasPrefix(clean, "Papers") {
		return "", os.ErrPermission
	}
	root := filepath.Join(s.FilesRoot, userKey)
	full := filepath.Join(root, clean)
	if !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return "", os.ErrPermission
	}
	return full, nil
}

func scanMime(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".pdf":
		return "application/pdf"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".webp":
		return "image/webp"
	}
	return mime.TypeByExtension(ext)
}

func (s *Server) scanUser(userKey string) ([]store.Document, error) {
	st, err := s.Multi.ForUser(userKey)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(s.FilesRoot, userKey, "Papers")
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return st.ListDocs("")
	}
	inputs := make([]store.DocInput, 0)
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || !scanExts[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		fileInfo, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		docPath := "/Papers/" + filepath.ToSlash(rel)
		inputs = append(inputs, store.DocInput{
			Key:      userKey + ":" + docPath,
			Filename: name,
			Mime:     scanMime(name),
			Size:     fileInfo.Size(),
			Mtime:    fileInfo.ModTime().Unix(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	docs, err := st.SyncDocs(inputs)
	if err != nil {
		return nil, err
	}
	for _, doc := range docs {
		if doc.OCRStatus != "pending" {
			continue
		}
		local, err := s.localPath(userKey, doc.Key)
		if err != nil {
			_ = st.SetOCRFailure(doc.Key, err.Error())
			continue
		}
		data, err := os.ReadFile(local)
		if err != nil {
			_ = st.SetOCRFailure(doc.Key, err.Error())
			continue
		}
		if _, _, err := s.startOCR(st, doc.Key, doc.Filename, doc.Mime, data); err != nil {
			_ = st.SetOCRFailure(doc.Key, err.Error())
		}
	}
	return docs, nil
}
