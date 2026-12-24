package main

import (
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sangtd05/papers/internal/ocr"
	"github.com/sangtd05/papers/internal/server"
	"github.com/sangtd05/papers/internal/store"
)

var Version = "dev"
var GitHash = "unknown"

func opt(env, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		return v
	}
	return fallback
}

func redactDB(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		return u.Redacted()
	}
	return raw
}

func intOpt(env string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func main() {
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Printf("%s (%s)\n", Version, GitHash)
		return
	}
	addr := opt("PAPERS_ADDR", "0.0.0.0:8098")
	base := opt("PAPERS_BASE", "/papersapi")
	db := opt("PAPERS_DB", "")
	if db == "" {
		log.Fatal("PAPERS_DB is required (mysql://user:***@host:3306/database)")
	}
	maxPages := intOpt("PAPERS_MAX_OCR_PAGES", 25)
	maxUploadMB := intOpt("PAPERS_MAX_UPLOAD_MB", 100)
	if maxUploadMB < 1 {
		maxUploadMB = 1
	}
	extractor := ocr.New(opt("PAPERS_TESSERACT", "tesseract"), opt("PAPERS_OCR_LANG", "vie+eng"), maxPages)
	log.Printf("using db %s", redactDB(db))
	multi, err := store.NewMulti(db)
	if err != nil {
		log.Fatal("Failed to initialise database: ", err)
	}
	defer multi.Close()
	srv := server.New(strings.TrimSpace(addr), strings.TrimRight(base, "/"), multi, extractor, int64(maxUploadMB)<<20)
	srv.FilesRoot = strings.TrimSpace(opt("PAPERS_FILES_ROOT", ""))
	if raw := strings.TrimSpace(opt("PAPERS_SCAN_INTERVAL", "")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			srv.ScanInterval = d
		}
	}
	if err := srv.Start(); err != nil {
		log.Fatal(err)
	}
}
