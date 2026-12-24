package store

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
)

var tablePattern = regexp.MustCompile(`\b(documents)\b`)

type prefixDB struct {
	db     *sql.DB
	prefix string
}

func newPrefixDB(db *sql.DB, prefix string) *prefixDB {
	return &prefixDB{db: db, prefix: prefix}
}

func (p *prefixDB) query(q string) string {
	if p.prefix == "" {
		return q
	}
	return tablePattern.ReplaceAllStringFunc(q, func(name string) string {
		return p.prefix + name
	})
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

func parseDSN(connStr string) (string, error) {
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

func OpenRaw(connStr string) (*sql.DB, error) {
	dsn, err := parseDSN(connStr)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func EnsureUserSchema(raw *sql.DB, prefix string) error {
	if prefix == "" {
		return fmt.Errorf("user schema prefix required")
	}
	p := newPrefixDB(raw, prefix)
	statements := []string{
		`create table if not exists documents (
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
	}
	for _, stmt := range statements {
		if _, err := p.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}
