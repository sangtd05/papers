package ocr

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/disintegration/imaging"
	"github.com/sangtd05/papers/internal/textnorm"
)

type Extractor struct {
	Tesseract string
	Lang      string
	MaxPages  int
}

type Result struct {
	Text          string
	Pages         int
	Thumb         []byte
	ThumbMime     string
	SuggestedType string
	SuggestedDate string
}

func New(tesseract, lang string, maxPages int) *Extractor {
	if tesseract == "" {
		tesseract = "tesseract"
	}
	if lang == "" {
		lang = "vie+eng"
	}
	if maxPages <= 0 {
		maxPages = 25
	}
	return &Extractor{Tesseract: tesseract, Lang: lang, MaxPages: maxPages}
}

func isPDF(data []byte, filename string) bool {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("%PDF")) {
		return true
	}
	if strings.EqualFold(filepath.Ext(filename), ".pdf") {
		i := len(data)
		if i > 1024 {
			i = 1024
		}
		return bytes.Contains(data[:i], []byte("%PDF"))
	}
	return false
}

func imageExt(filename, mime string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".tif", ".tiff", ".webp", ".bmp", ".gif":
		return ext
	}
	switch strings.ToLower(strings.Split(mime, ";")[0]) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/tiff":
		return ".tif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "image/gif":
		return ".gif"
	}
	return ""
}

func (e *Extractor) Process(ctx context.Context, filename, mime string, data []byte) (res Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			res = Result{}
			err = fmt.Errorf("ocr failed: %v", r)
		}
	}()
	if len(data) == 0 {
		return Result{}, fmt.Errorf("empty file")
	}
	dir, err := os.MkdirTemp("", "papers-ocr-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)

	if isPDF(data, filename) {
		path := filepath.Join(dir, "input.pdf")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return Result{}, err
		}
		text, pages := e.pdfText(ctx, path)
		if countAlphaNum(text) < 40 {
			ocrText, ocrPages, err := e.ocrPDF(ctx, dir, path)
			if err != nil {
				return Result{}, err
			}
			text = ocrText
			if ocrPages > pages {
				pages = ocrPages
			}
		}
		thumb, thumbMime := e.pdfThumb(ctx, dir, path)
		text = cleanText(text)
		return Result{
			Text:          text,
			Pages:         pages,
			Thumb:         thumb,
			ThumbMime:     thumbMime,
			SuggestedType: SuggestType(text, filename),
			SuggestedDate: SuggestDate(text),
		}, nil
	}

	ext := imageExt(filename, mime)
	if ext == "" {
		return Result{}, fmt.Errorf("unsupported file type: %s", mime)
	}
	path := filepath.Join(dir, "input"+ext)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return Result{}, err
	}
	oriented, orientErr := orientImage(path, ext)
	ocrPath := path
	thumbData := data
	if orientErr == nil {
		defer os.Remove(oriented)
		ocrPath = oriented
		if orientedData, err := os.ReadFile(oriented); err == nil {
			thumbData = orientedData
		}
	}
	text, err := e.runTesseract(ctx, ocrPath)
	if err != nil {
		return Result{}, err
	}
	thumb, thumbMime := imageThumb(thumbData)
	text = cleanText(text)
	return Result{
		Text:          text,
		Pages:         1,
		Thumb:         thumb,
		ThumbMime:     thumbMime,
		SuggestedType: SuggestType(text, filename),
		SuggestedDate: SuggestDate(text),
	}, nil
}

func (e *Extractor) pdfText(ctx context.Context, path string) (string, int) {
	pages := e.pdfPages(ctx, path)
	out, err := exec.CommandContext(ctx, "pdftotext", "-layout", path, "-").Output()
	if err != nil {
		return "", pages
	}
	return string(out), pages
}

func (e *Extractor) pdfPages(ctx context.Context, path string) int {
	out, err := exec.CommandContext(ctx, "pdfinfo", path).Output()
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Pages:") {
			parts := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "Pages:"))
			if len(parts) > 0 {
				if n, err := strconv.Atoi(parts[0]); err == nil {
					return n
				}
			}
		}
	}
	return 0
}

func (e *Extractor) ocrPDF(ctx context.Context, dir, path string) (string, int, error) {
	prefix := filepath.Join(dir, "page")
	args := []string{"-r", "180", "-jpeg", "-f", "1", "-l", strconv.Itoa(e.MaxPages), path, prefix}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "pdftoppm", args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", 0, fmt.Errorf("render pdf pages: %s", msg)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, err
	}
	files := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, "page-") && strings.HasSuffix(strings.ToLower(name), ".jpg") {
			files = append(files, filepath.Join(dir, name))
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return "", 0, fmt.Errorf("no pages rendered from pdf")
	}
	parts := make([]string, 0, len(files))
	for _, file := range files {
		text, err := e.runTesseract(ctx, file)
		if err != nil {
			return "", 0, err
		}
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n"), len(files), nil
}

func (e *Extractor) pdfThumb(ctx context.Context, dir, path string) ([]byte, string) {
	prefix := filepath.Join(dir, "thumb")
	cmd := exec.CommandContext(ctx, "pdftoppm", "-f", "1", "-l", "1", "-singlefile", "-jpeg", "-scale-to", "480", path, prefix)
	if err := cmd.Run(); err != nil {
		return nil, ""
	}
	for _, name := range []string{"thumb.jpg", "thumb.jpeg", "thumb"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil && len(data) > 0 {
			return data, "image/jpeg"
		}
	}
	return nil, ""
}

func orientImage(path, ext string) (string, error) {
	img, err := imaging.Open(path, imaging.AutoOrientation(true))
	if err != nil {
		return "", err
	}
	out := path + ".oriented.jpg"
	if strings.EqualFold(ext, ".png") {
		out = path + ".oriented.png"
		if err := imaging.Save(img, out, imaging.PNGCompressionLevel(6)); err != nil {
			return "", err
		}
		return out, nil
	}
	if err := imaging.Save(img, out, imaging.JPEGQuality(95)); err != nil {
		return "", err
	}
	return out, nil
}

func (e *Extractor) runTesseract(ctx context.Context, path string) (string, error) {
	cmd := exec.CommandContext(ctx, e.Tesseract, path, "stdout", "-l", e.Lang, "--psm", "3")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("tesseract: %s", msg)
	}
	return string(out), nil
}

var multiBlank = regexp.MustCompile(`\n{3,}`)

func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\f", "\n\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	s = strings.Join(lines, "\n")
	s = multiBlank.ReplaceAllString(s, "\n\n")
	s = strings.TrimSpace(s)
	if len(s) > 2_000_000 {
		r := []rune(s)
		s = string(r[:1_000_000])
	}
	return s
}

func countAlphaNum(s string) int {
	n := 0
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || (r >= 'à' && r <= 'ỹ') || (r >= 'À' && r <= 'Ỹ') {
			n++
		}
	}
	return n
}

func imageThumb(data []byte) ([]byte, string) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ""
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, ""
	}
	const maxSide = 480
	scale := 1.0
	if w > maxSide || h > maxSide {
		scale = math.Min(float64(maxSide)/float64(w), float64(maxSide)/float64(h))
	}
	nw := int(math.Round(float64(w) * scale))
	nh := int(math.Round(float64(h) * scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := (float64(y)+0.5)*float64(h)/float64(nh) - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= h {
			y1 = h - 1
		}
		fy := sy - float64(y0)
		for x := 0; x < nw; x++ {
			sx := (float64(x)+0.5)*float64(w)/float64(nw) - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= w {
				x1 = w - 1
			}
			fx := sx - float64(x0)
			c00 := src.NRGBAAt(x0, y0)
			c10 := src.NRGBAAt(x1, y0)
			c01 := src.NRGBAAt(x0, y1)
			c11 := src.NRGBAAt(x1, y1)
			mix := func(a, b, c, d float64) uint8 {
				top := a*(1-fx) + b*fx
				bot := c*(1-fx) + d*fx
				return uint8(math.Round(top*(1-fy) + bot*fy))
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: mix(float64(c00.R), float64(c10.R), float64(c01.R), float64(c11.R)),
				G: mix(float64(c00.G), float64(c10.G), float64(c01.G), float64(c11.G)),
				B: mix(float64(c00.B), float64(c10.B), float64(c01.B), float64(c11.B)),
				A: mix(float64(c00.A), float64(c10.A), float64(c01.A), float64(c11.A)),
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, ""
	}
	return buf.Bytes(), "image/jpeg"
}

var (
	vnDateRe  = regexp.MustCompile(`(?i)ng[àa]y\s+(\d{1,2})\s+th[áa]ng\s+(\d{1,2})\s+n[ăa]m\s+(\d{4})`)
	isoDateRe = regexp.MustCompile(`\b((?:19|20)\d{2})[-/.](\d{1,2})[-/.](\d{1,2})\b`)
	numDateRe = regexp.MustCompile(`\b(\d{1,2})[/.-](\d{1,2})[/.-]((?:19|20)\d{2})\b`)
)

func validDate(y, m, d int) string {
	if y < 1940 || y > time.Now().Year()+1 || m < 1 || m > 12 || d < 1 {
		return ""
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func SuggestDate(text string) string {
	best := ""
	consider := func(y, m, d int) {
		if v := validDate(y, m, d); v != "" && v > best {
			best = v
		}
	}
	for _, m := range vnDateRe.FindAllStringSubmatch(text, 30) {
		if len(m) == 4 {
			consider(atoi(m[3]), atoi(m[2]), atoi(m[1]))
		}
	}
	for _, m := range isoDateRe.FindAllStringSubmatch(text, 30) {
		if len(m) == 4 {
			consider(atoi(m[1]), atoi(m[2]), atoi(m[3]))
		}
	}
	for _, m := range numDateRe.FindAllStringSubmatch(text, 30) {
		if len(m) != 4 {
			continue
		}
		a, b, y := atoi(m[1]), atoi(m[2]), atoi(m[3])
		if d := validDate(y, b, a); d != "" {
			if d > best {
				best = d
			}
			continue
		}
		if d := validDate(y, a, b); d != "" && d > best {
			best = d
		}
	}
	return best
}

var typeRules = []struct {
	name     string
	keywords []string
}{
	{"Medical", []string{"benh vien", "kham benh", "xet nghiem", "sieu am", "noi soi", "toa thuoc", "don thuoc", "benh an", "phong kham", "bac si", "y te", "medical", "hospital", "clinic", "prescription", "test result", "health check", "diagnosis", "patient"}},
	{"Identity", []string{"can cuoc", "cmnd", "cccd", "ho chieu", "passport", "giay phep lai xe", "driver license", "identity card", "khai sinh", "birth certificate"}},
	{"Invoice", []string{"hoa don", "invoice", "vat", "tien dien", "tien nuoc", "cuoc phi", "bill"}},
	{"Receipt", []string{"bien nhan", "receipt", "phieu thu", "xac nhan chuyen khoan", "chuyen tien", "payment confirmation", "thanh toan"}},
	{"Contract", []string{"hop dong", "contract", "agreement"}},
	{"Certificate", []string{"giay chung nhan", "chung chi", "certificate", "bang tot nghiep", "degree", "diploma"}},
}

func SuggestType(text, filename string) string {
	hay := textnorm.Normalize(filename + " " + text)
	for _, rule := range typeRules {
		for _, kw := range rule.keywords {
			if strings.Contains(hay, kw) {
				return rule.name
			}
		}
	}
	return ""
}
