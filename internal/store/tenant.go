package store

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

var tablePattern = regexp.MustCompile(`\b(documents)\b`)

type dialectKind int

const (
	dialectMySQL dialectKind = iota
	dialectPostgres
	dialectSQLite
)

func (k dialectKind) nowExpr() string {
	switch k {
	case dialectPostgres:
		return `(now() at time zone 'utc')`
	case dialectSQLite:
		return `current_timestamp`
	default:
		return `utc_timestamp(6)`
	}
}

func (k dialectKind) thumbHasExpr(col string) string {
	if k == dialectPostgres {
		return `case when ` + col + ` is not null and octet_length(` + col + `) > 0 then 1 else 0 end`
	}
	return `case when ` + col + ` is not null and length(` + col + `) > 0 then 1 else 0 end`
}

func (k dialectKind) epochExpr(col string) string {
	switch k {
	case dialectPostgres:
		return `cast(floor(extract(epoch from ` + col + `)) as bigint)`
	case dialectSQLite:
		return `cast(strftime('%s', ` + col + `) as integer)`
	default:
		return `cast(unix_timestamp(` + col + `) as signed)`
	}
}

type prefixDB struct {
	db     *sql.DB
	prefix string
	kind   dialectKind
}

func newPrefixDB(db *sql.DB, prefix string, kind dialectKind) *prefixDB {
	return &prefixDB{db: db, prefix: prefix, kind: kind}
}

func (p *prefixDB) query(q string) string {
	if p.prefix != "" {
		q = tablePattern.ReplaceAllStringFunc(q, func(name string) string {
			return p.prefix + name
		})
	}
	if p.kind != dialectMySQL {
		q = strings.ReplaceAll(q, "utc_timestamp(6)", p.kind.nowExpr())
	}
	if p.kind == dialectPostgres {
		q = numberedPlaceholders(q)
	}
	return q
}

func numberedPlaceholders(q string) string {
	var b strings.Builder
	b.Grow(len(q) + 8)
	n := 0
	for i := 0; i < len(q); i++ {
		if q[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(q[i])
	}
	return b.String()
}

func (p *prefixDB) Exec(q string, args ...any) (sql.Result, error) {
	return p.db.ExecContext(context.Background(), p.query(q), args...)
}

func (p *prefixDB) Query(q string, args ...any) (*sql.Rows, error) {
	return p.db.QueryContext(context.Background(), p.query(q), args...)
}

func (p *prefixDB) QueryRow(q string, args ...any) *sql.Row {
	return p.db.QueryRowContext(context.Background(), p.query(q), args...)
}

func (p *prefixDB) Begin() (*prefixTx, error) {
	tx, err := p.db.Begin()
	if err != nil {
		return nil, err
	}
	return &prefixTx{tx: tx, p: p}, nil
}

func (p *prefixDB) Close() error {
	if p.prefix != "" {
		return nil
	}
	return p.db.Close()
}

type prefixTx struct {
	tx *sql.Tx
	p  *prefixDB
}

func (t *prefixTx) Exec(q string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(context.Background(), t.p.query(q), args...)
}

func (t *prefixTx) Query(q string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(context.Background(), t.p.query(q), args...)
}

func (t *prefixTx) QueryRow(q string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(context.Background(), t.p.query(q), args...)
}

func (t *prefixTx) Commit() error   { return t.tx.Commit() }
func (t *prefixTx) Rollback() error { return t.tx.Rollback() }

func parseMySQLDSN(connStr string) (string, error) {
	u, err := url.Parse(connStr)
	if err != nil {
		return "", fmt.Errorf("parse mysql url: %w", err)
	}
	if u.Scheme != "mysql" && u.Scheme != "mariadb" {
		return "", fmt.Errorf("unsupported mysql scheme %q", u.Scheme)
	}
	host := u.Host
	if host == "" {
		host = "localhost:3306"
	} else if _, _, err := net.SplitHostPort(host); err != nil {
		h := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		host = net.JoinHostPort(h, "3306")
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if dbName == "" {
		return "", fmt.Errorf("mysql database name missing")
	}
	cfg, err := mysqldriver.ParseDSN(fmt.Sprintf("u:p@tcp(%s)/%s?%s", host, dbName, u.Query().Encode()))
	if err != nil {
		return "", fmt.Errorf("parse mysql options: %w", err)
	}
	cfg.User = ""
	cfg.Passwd = ""
	if u.User != nil {
		cfg.User = u.User.Username()
		if pass, ok := u.User.Password(); ok {
			cfg.Passwd = pass
		}
	}
	cfg.Net = "tcp"
	cfg.Addr = host
	cfg.DBName = dbName
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = false
	return cfg.FormatDSN(), nil
}

func parseSQLiteDSN(connStr string) (string, error) {
	rest := connStr
	if i := strings.IndexByte(rest, ':'); i >= 0 {
		rest = rest[i+1:]
	}
	rest = strings.TrimPrefix(rest, "//")
	if rest == "" {
		return "", fmt.Errorf("sqlite database path missing")
	}
	path, query := rest, ""
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		path, query = rest[:i], rest[i+1:]
	}
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("sqlite database path missing")
	}
	params, err := url.ParseQuery(query)
	if err != nil {
		return "", fmt.Errorf("parse sqlite options: %w", err)
	}
	params.Add("_pragma", "busy_timeout(5000)")
	params.Add("_pragma", "journal_mode(WAL)")
	base := "file:" + path
	if path == ":memory:" {
		base = "file::memory:"
		params.Set("cache", "shared")
	}
	return base + "?" + params.Encode(), nil
}

func parseConn(connStr string) (string, string, dialectKind, error) {
	lower := strings.ToLower(strings.TrimSpace(connStr))
	switch {
	case strings.HasPrefix(lower, "mysql:"), strings.HasPrefix(lower, "mariadb:"):
		dsn, err := parseMySQLDSN(connStr)
		return "mysql", dsn, dialectMySQL, err
	case strings.HasPrefix(lower, "postgres:"), strings.HasPrefix(lower, "postgresql:"):
		u, err := url.Parse(connStr)
		if err != nil {
			return "", "", dialectPostgres, fmt.Errorf("parse postgres url: %w", err)
		}
		if strings.TrimPrefix(u.Path, "/") == "" {
			return "", "", dialectPostgres, fmt.Errorf("postgres database name missing")
		}
		return "pgx", connStr, dialectPostgres, nil
	case strings.HasPrefix(lower, "sqlite:"), strings.HasPrefix(lower, "sqlite3:"):
		dsn, err := parseSQLiteDSN(connStr)
		return "sqlite", dsn, dialectSQLite, err
	default:
		return "", "", dialectMySQL, fmt.Errorf("unsupported database url scheme (use mysql, postgres or sqlite)")
	}
}

func OpenRaw(connStr string) (*sql.DB, dialectKind, error) {
	driver, dsn, kind, err := parseConn(connStr)
	if err != nil {
		return nil, kind, err
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, kind, err
	}
	if kind == dialectSQLite {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, kind, err
	}
	return db, kind, nil
}

func userRegistryDDL(kind dialectKind) string {
	switch kind {
	case dialectPostgres:
		return `create table if not exists papers_users (
			user_key text not null primary key,
			prefix text not null unique,
			created_at timestamp(6) not null
		)`
	case dialectSQLite:
		return `create table if not exists papers_users (
			user_key text not null primary key,
			prefix text not null unique,
			created_at text not null
		)`
	default:
		return `create table if not exists papers_users (
			user_key varchar(191) not null primary key,
			prefix varchar(64) not null unique,
			created_at datetime(6) not null
		) engine=InnoDB default charset=utf8mb4 collate=utf8mb4_unicode_ci`
	}
}

func insertUserSQL(kind dialectKind) string {
	switch kind {
	case dialectPostgres:
		return `insert into papers_users (user_key, prefix, created_at) values (?, ?, utc_timestamp(6)) on conflict do nothing`
	case dialectSQLite:
		return `insert or ignore into papers_users (user_key, prefix, created_at) values (?, ?, utc_timestamp(6))`
	default:
		return `insert ignore into papers_users (user_key, prefix, created_at) values (?, ?, utc_timestamp(6))`
	}
}

func EnsureUserSchema(kind dialectKind, raw *sql.DB, prefix string) error {
	if prefix == "" {
		return fmt.Errorf("user schema prefix required")
	}
	p := newPrefixDB(raw, prefix, kind)
	for _, stmt := range userSchemaStatements(kind) {
		if _, err := p.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func userSchemaStatements(kind dialectKind) []string {
	switch kind {
	case dialectPostgres:
		return []string{`create table if not exists documents (
			id bigserial primary key,
			doc_key text not null unique,
			filename text not null default '',
			mime text not null default '',
			size_bytes bigint not null default 0,
			mtime bigint not null default 0,
			title text not null default '',
			doc_type text not null default '',
			correspondent text not null default '',
			doc_date text not null default '',
			tags text not null default '[]',
			notes text null,
			ocr_status text not null default 'pending',
			ocr_error text not null default '',
			ocr_text text null,
			ocr_norm text null,
			search_text text null,
			ocr_pages integer not null default 0,
			ocr_chars integer not null default 0,
			thumb bytea null,
			thumb_mime text not null default '',
			processed_at timestamp(6) null,
			created_at timestamp(6) not null,
			updated_at timestamp(6) not null
		)`}
	case dialectSQLite:
		return []string{`create table if not exists documents (
			id integer primary key autoincrement,
			doc_key text not null unique,
			filename text not null default '',
			mime text not null default '',
			size_bytes integer not null default 0,
			mtime integer not null default 0,
			title text not null default '',
			doc_type text not null default '',
			correspondent text not null default '',
			doc_date text not null default '',
			tags text not null default '[]',
			notes text null,
			ocr_status text not null default 'pending',
			ocr_error text not null default '',
			ocr_text text null,
			ocr_norm text null,
			search_text text null,
			ocr_pages integer not null default 0,
			ocr_chars integer not null default 0,
			thumb blob null,
			thumb_mime text not null default '',
			processed_at text null,
			created_at text not null,
			updated_at text not null
		)`}
	default:
		return []string{`create table if not exists documents (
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
		) engine=InnoDB default charset=utf8mb4 collate=utf8mb4_unicode_ci`}
	}
}
