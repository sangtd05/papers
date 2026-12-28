# Papers

Paperless-style document manager for OpenCloud. Scanned documents and PDFs stay in the `/Papers` folder of the user's personal OpenCloud space; metadata and OCR text are stored in MySQL, PostgreSQL or SQLite. The OpenCloud web extension in `web/` is installed as the `papers` app.

![Screenshot](picture.png)

## Features

- Library sidebar with All documents, Processing and OCR failed shelves, plus collapsible Document types, Correspondents, Tags and Years filters with counts
- Resizable sidebar, grid and list views, drag-and-drop upload, and hidden scrollbars
- OCR with Tesseract (`vie+eng`) and poppler: PDFs with a text layer are read directly, scanned PDFs and images are OCR'd page by page
- Automatic document date and type suggestions, full-text search across metadata and OCR text, thumbnails
- Right-hand document panel for editing title, type, correspondent, date, tags and notes, reading/copying OCR text, opening the original file and reprocessing OCR
- Calino light/dark palette and Fira Sans / Alfa Slab One typography

## Architecture

- `cmd/papers`, `internal/server` — Go HTTP backend, authenticated by OpenCloud's proxy via `X-Remote-User`
- `internal/store` — MySQL, PostgreSQL and SQLite storage with per-user prefixed tables (`u_<hash>_documents`, registry `papers_users`)
- `internal/ocr` — poppler + Tesseract extraction, thumbnails and metadata suggestions
- `web/` — Vue 3 extension for OpenCloud
- `deploy/Dockerfile` — multi-stage Go image with poppler-utils and Tesseract language data

Original files remain in OpenCloud. The frontend scans `/Papers`, syncs the file list to the backend, then sends each pending file's bytes to the OCR endpoint; the backend extracts text, creates a thumbnail and stores the result in the database.

The backend picks the database driver from the `PAPERS_DB` URL scheme:

- `mysql://user:pass@host:3306/papers` or `mariadb://...`
- `postgres://user:pass@host:5432/papers?sslmode=disable` or `postgresql://...`
- `sqlite:///var/lib/papers/papers.db`, `sqlite://./papers.db` or `sqlite://:memory:`

## Environment

| Variable | Default | Description |
| --- | --- | --- |
| `PAPERS_ADDR` | `0.0.0.0:8098` | Listen address |
| `PAPERS_BASE` | `/papersapi` | URL prefix for the backend API |
| `PAPERS_DB` | required | Database URL, `mysql://user:***@host:3306/papers`, `postgres://user:***@host:5432/papers` or `sqlite:///path/papers.db` |
| `PAPERS_TESSERACT` | `tesseract` | Tesseract executable |
| `PAPERS_OCR_LANG` | `vie+eng` | Tesseract language list |
| `PAPERS_MAX_OCR_PAGES` | `25` | Maximum PDF pages OCR'd per document |
| `PAPERS_MAX_UPLOAD_MB` | `100` | Maximum upload size |

## OpenCloud integration

`proxy.yaml`:

```yaml
additional_policies:
  - name: default
    routes:
      - endpoint: /papersapi/
        backend: http://papers:8098
        remote_user_header: X-Remote-User
        skip_x_access_token: true
```

Install the web extension folder at `config/opencloud/apps/papers` and restart OpenCloud. The app is available at `/papers/`.

## API

- `GET /papersapi/api/documents?q=` — list documents, optional full-text search
- `POST /papersapi/api/sync` — sync files found in `/Papers`
- `GET /papersapi/api/documents/{id}` — document details including OCR text
- `PUT /papersapi/api/documents/{id}` — update metadata
- `GET /papersapi/api/documents/{id}/thumb` — document thumbnail
- `POST /papersapi/api/documents/process?key=` — start OCR for uploaded file bytes

## Build

```bash
go build ./cmd/papers
cd web && pnpm install && pnpm check:types && pnpm build
```

## Release

Push a `v*` tag. GitHub Actions builds Linux amd64/arm64 binaries, the `papers-web-<tag>.zip` extension bundle and the multi-arch image `ghcr.io/sangtd05/papers:<tag>` plus `:latest`.

The Docker image needs `tesseract-ocr`, `tesseract-ocr-eng`, `tesseract-ocr-vie` and `poppler-utils`; these are installed in `deploy/Dockerfile`.

## License

Apache-2.0. See `LICENSE`.
