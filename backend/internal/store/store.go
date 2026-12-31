package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/migrations"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound              = errors.New("record not found")
	ErrRekeyCommittedWALBusy = errors.New("rekey committed under new key, but WAL truncation was blocked by an active reader")
)

// RekeyResult explicitly separates uncommitted failure, committed-with-busy-WAL, and full completion.
type RekeyResult struct {
	ReencryptedApps int
	Committed       bool
	WALTruncated    bool
	Busy            int
}

type txKey struct{}

// IsNotFound reports whether err is sql.ErrNoRows or ErrNotFound.
func IsNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrNotFound)
}

// IsUniqueViolation reports whether err is a SQLite UNIQUE/PRIMARY KEY constraint violation.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "unique constraint failed") || strings.Contains(low, "primary key constraint failed")
}

// OpenOptions configures SQLite WAL lifecycle.
type OpenOptions struct {
	DisableAutoCheckpoint bool
	ReadOnly              bool
}

// Store owns the zero-CGO SQLite WAL single-writer & multi-reader pools and sqlc queries.
type Store struct {
	Writer                    *sql.DB
	Reader                    *sql.DB
	dbPath                    string
	dataDir                   string
	rekeyBeforePostCheckpoint func()
}

// Open initializes SQLite WAL with Writer (1 conn, BEGIN IMMEDIATE) and Reader (6 conns, query_only).
// Pass dataDir == "" for an isolated in-memory test database.
func Open(dataDir string) (*Store, error) {
	return OpenWithOptions(dataDir, OpenOptions{})
}

func OpenWithOptions(dataDir string, opts OpenOptions) (*Store, error) {
	return open(dataDir, opts, !opts.ReadOnly)
}

// OpenExisting never initializes or migrates an operator-supplied database.
func OpenExisting(dataDir string, opts OpenOptions) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("database directory required")
	}
	return open(dataDir, opts, false)
}

func open(dataDir string, opts OpenOptions, initialize bool) (*Store, error) {
	var writerDSN, readerDSN, dbPath string
	if strings.TrimSpace(dataDir) == "" {
		name := kit.NewID("mem")
		writerDSN = fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate", name)
		readerDSN = writerDSN
		dbPath = ":memory:"
	} else {
		path, err := filepath.Abs(filepath.Join(dataDir, "payhex.db"))
		if err != nil {
			return nil, err
		}
		dbPath = path
		if initialize {
			if _, err := os.Stat(path); err == nil {
				initialize = false
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
		if initialize {
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				return nil, err
			}
		} else {
			fi, err := os.Stat(path)
			if err != nil {
				return nil, err
			}
			if !fi.Mode().IsRegular() || fi.Size() == 0 {
				return nil, fmt.Errorf("expected a non-empty SQLite database at %s", path)
			}
		}
		base := (&url.URL{Scheme: "file", Path: path}).String() + "?"
		wp := url.Values{}
		if !initialize {
			wp.Set("mode", "rw")
		}
		wp.Add("_pragma", "journal_mode(WAL)")
		wp.Add("_pragma", "synchronous(FULL)")
		wp.Add("_pragma", "busy_timeout(5000)")
		wp.Add("_pragma", "foreign_keys(1)")
		wp.Add("_pragma", "cache_size(-16000)")
		if opts.DisableAutoCheckpoint {
			wp.Add("_pragma", "wal_autocheckpoint(0)")
		}
		wp.Set("_txlock", "immediate")
		writerDSN = base + wp.Encode()

		rp := url.Values{}
		rp.Set("mode", "ro")
		rp.Add("_pragma", "busy_timeout(5000)")
		rp.Add("_pragma", "foreign_keys(1)")
		rp.Add("_pragma", "cache_size(-8000)")
		rp.Add("_pragma", "query_only(1)")
		readerDSN = base + rp.Encode()
	}

	if !initialize {
		if dbPath == ":memory:" {
			return nil, fmt.Errorf("existing database required")
		}
		db, err := sql.Open("sqlite", readerDSN)
		if err != nil {
			return nil, err
		}
		if err := verifySchema(db); err != nil {
			db.Close()
			if opts.ReadOnly {
				low := strings.ToLower(err.Error())
				if strings.Contains(low, "readonly") || strings.Contains(low, "unable to open") {
					return nil, fmt.Errorf("%w (SQLite WAL read-only inspection requires a writable directory for -shm; copy the consistent backup into an isolated writable recovery directory before running verify-db)", err)
				}
			}
			return nil, err
		}
		if opts.ReadOnly {
			return &Store{Reader: db, dbPath: dbPath, dataDir: dataDir}, nil
		}
		if err := db.Close(); err != nil {
			return nil, err
		}
	}
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)

	if initialize {
		if err := runMigrations(writer); err != nil {
			writer.Close()
			return nil, fmt.Errorf("run migrations: %w", err)
		}
	}
	if err := verifySchema(writer); err != nil {
		writer.Close()
		return nil, err
	}
	if dbPath != ":memory:" {
		if err := os.Chmod(dbPath, 0o600); err != nil {
			writer.Close()
			return nil, err
		}
	}

	reader, err := sql.Open("sqlite", readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	if dbPath == ":memory:" {
		reader.SetMaxOpenConns(1)
	} else {
		reader.SetMaxOpenConns(6)
		reader.SetMaxIdleConns(6)
	}

	return &Store{Writer: writer, Reader: reader, dbPath: dbPath, dataDir: strings.TrimSpace(dataDir)}, nil
}

func runMigrations(conn *sql.DB) error {
	p, err := goose.NewProvider(goose.DialectSQLite3, conn, migrations.FS)
	if err != nil {
		return err
	}
	_, err = p.Up(context.Background())
	return err
}

// MigrateExisting is an explicit offline operation. Opening, verifying or serving
// an existing database must never implicitly upgrade it.
func MigrateExisting(dataDir string) error {
	if strings.TrimSpace(dataDir) == "" {
		return fmt.Errorf("existing database directory required")
	}
	path, err := filepath.Abs(filepath.Join(dataDir, "payhex.db"))
	if err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() == 0 {
		return fmt.Errorf("expected a non-empty SQLite database at %s", path)
	}
	base := (&url.URL{Scheme: "file", Path: path}).String() + "?"
	params := url.Values{}
	params.Set("mode", "rw")
	params.Add("_pragma", "synchronous(FULL)")
	params.Add("_pragma", "busy_timeout(5000)")
	params.Add("_pragma", "foreign_keys(1)")
	params.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", base+params.Encode())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var version, applied int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 2 {
		return verifySchema(db)
	}
	if version != 1 {
		return fmt.Errorf("unsupported database version %d", version)
	}
	if err := db.QueryRow("SELECT MAX(version_id) FROM goose_db_version WHERE is_applied=1").Scan(&applied); err != nil {
		return err
	}
	if applied != version {
		return fmt.Errorf("database migration history does not match version %d", version)
	}
	if _, err := db.Exec("SELECT t.sweep_log_index, t.sweep_batch_id, a.brand_name, a.brand_logo_url FROM transfers t JOIN applications a ON a.id=t.app_id LIMIT 0"); err != nil {
		return fmt.Errorf("unsupported PayHex schema: %w", err)
	}
	// Require exclusive offline access before modifying the schema (blocks if server or Litestream still holds a WAL reader).
	var busy, logFrames, checkpointed int
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("pre-migration wal_checkpoint(TRUNCATE) failed: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("migration aborted before modifying database: wal_checkpoint busy=%d; stop all running payhex and backup processes first", busy)
	}
	if err := runMigrations(db); err != nil {
		return err
	}
	if err := verifySchema(db); err != nil {
		return err
	}
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("post-migration wal_checkpoint(TRUNCATE) failed: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("migration committed, but post-migration wal_checkpoint was busy=%d", busy)
	}
	return nil
}

func verifySchema(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 1 {
		return fmt.Errorf("database upgrade required: stop the server, back up the database and run payhex migrate-db --data-dir <directory>")
	}
	if version != 2 {
		return fmt.Errorf("unsupported PayHex database version %d, preserve the original database and issued addresses", version)
	}
	_, err := db.Exec("SELECT t.sweep_log_index, t.sweep_batch_id, a.brand_accent FROM transfers t JOIN applications a ON a.id=t.app_id LIMIT 0")
	return err
}

func (s *Store) Close() error {
	var firstErr error
	if s.Reader != nil && s.Reader != s.Writer {
		if err := s.Reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.Writer != nil {
		if err := s.Writer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Store) DBPath() string { return s.dbPath }

func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.Reader.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

func (s *Store) Read(ctx context.Context) *Queries {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok && tx != nil {
		return New(tx)
	}
	return New(s.Reader)
}

func (s *Store) Write(ctx context.Context) *Queries {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok && tx != nil {
		return New(tx)
	}
	return New(s.Writer)
}

// WithinTx executes fn inside a serialized SQLite BEGIN IMMEDIATE write transaction.
func (s *Store) WithinTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		return fn(ctx)
	}
	tx, err := s.Writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin write tx: %w", err)
	}
	defer tx.Rollback()
	txCtx := context.WithValue(ctx, txKey{}, tx)
	if err := fn(txCtx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit write tx: %w", err)
	}
	return nil
}

// WithinReadTx executes fn inside a read-only MVCC snapshot transaction on Reader.
func (s *Store) WithinReadTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		return fn(ctx)
	}
	tx, err := s.Reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin read tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return fn(context.WithValue(ctx, txKey{}, tx))
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	return s.Write(ctx).UpsertSystemSetting(ctx, UpsertSystemSettingParams{
		Key:       key,
		Value:     value,
		UpdatedAt: kit.NowUTC(),
	})
}

func (s *Store) AppendAudit(ctx context.Context, actor, action, entityType, entityID string, detail map[string]any, clientIP string) error {
	b, _ := json.Marshal(detail)
	if len(b) == 0 {
		b = []byte("{}")
	}
	return s.Write(ctx).AppendAuditLog(ctx, AppendAuditLogParams{
		ID:         kit.NewID("aud"),
		Actor:      actor,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		DetailJson: string(b),
		ClientIp:   clientIP,
		CreatedAt:  kit.NowUTC(),
	})
}

func (s *Store) WALSizeBytes() int64 {
	if s.dbPath == "" || s.dbPath == ":memory:" {
		return 0
	}
	info, err := os.Stat(s.dbPath + "-wal")
	if err != nil {
		return 0
	}
	return info.Size()
}

type InvariantReport struct {
	Applications                int64  `json:"applications"`
	Receivers                   int64  `json:"receivers"`
	Transfers                   int64  `json:"transfers"`
	PendingSweeps               int64  `json:"pending_sweeps"`
	InvalidRecoveries           int64  `json:"invalid_recoveries"`
	IntegrityOK                 bool   `json:"integrity_ok"`
	OrderPaidMismatches         int64  `json:"order_paid_mismatches"`
	QuarantinedSweepViolations  int64  `json:"quarantined_sweep_violations"`
	UncleanAutoCreditViolations int64  `json:"unclean_auto_credit_violations"`
	WALSizeBytes                int64  `json:"wal_size_bytes"`
	CheckedAt                   string `json:"checked_at"`
}

func (r InvariantReport) Healthy() bool {
	return r.IntegrityOK && r.InvalidRecoveries == 0 && r.OrderPaidMismatches == 0 && r.QuarantinedSweepViolations == 0 && r.UncleanAutoCreditViolations == 0
}

func (s *Store) VerifyInvariants(ctx context.Context) (InvariantReport, error) {
	rep := InvariantReport{
		WALSizeBytes: s.WALSizeBytes(),
		CheckedAt:    kit.NowUTC(),
	}
	var integrity string
	if err := s.Reader.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&integrity); err != nil {
		return rep, fmt.Errorf("sqlite quick_check: %w", err)
	}
	rep.IntegrityOK = strings.EqualFold(strings.TrimSpace(integrity), "ok")

	err := s.WithinReadTx(ctx, func(txCtx context.Context) error {
		q := s.Read(txCtx)
		var err error
		counts, err := q.LedgerCounts(txCtx)
		if err != nil {
			return err
		}
		rep.Applications, rep.Receivers = counts.Applications, counts.Receivers
		rep.Transfers, rep.PendingSweeps = counts.Transfers, counts.PendingSweeps
		if rep.InvalidRecoveries, err = q.CountInvalidRecoveries(txCtx); err != nil {
			return err
		}
		if rep.OrderPaidMismatches, err = q.CountOrderPaidMismatches(txCtx); err != nil {
			return err
		}
		if rep.QuarantinedSweepViolations, err = q.CountQuarantinedSweepViolations(txCtx); err != nil {
			return err
		}
		if rep.UncleanAutoCreditViolations, err = q.CountUncleanAutoCreditViolations(txCtx); err != nil {
			return err
		}
		return nil
	})
	return rep, err
}

func (s *Store) OptimizeAndGC(ctx context.Context, expiredSessionBefore string) error {
	if err := s.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.Write(txCtx)
		return q.DeleteExpiredAdminSessions(txCtx, expiredSessionBefore)
	}); err != nil {
		return err
	}
	_, err := s.Writer.ExecContext(ctx, `PRAGMA optimize`)
	return err
}

// RekeyWebhookSecrets atomically re-encrypts both current and grace-period previous webhook secrets
// under a new master key and truncates the WAL file (for offline `payhex rekey`).
// It distinguishes:
//   - Committed=false: database untouched (e.g. pre-check WAL busy or wrong old key).
//   - Committed=true, WALTruncated=false: database already uses newKey, but post-commit WAL truncation was blocked.
//   - Committed=true, WALTruncated=true: fully complete and WAL truncated.
func (s *Store) RekeyWebhookSecrets(ctx context.Context, oldKey, newKey []byte) (RekeyResult, error) {
	var res RekeyResult
	if s.dbPath != ":memory:" {
		var busy, logFrames, checkpointed int
		if err := s.Writer.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
			return res, fmt.Errorf("pre-rekey wal_checkpoint(TRUNCATE) failed before modifying database: %w", err)
		}
		if busy != 0 {
			res.Busy = busy
			return res, fmt.Errorf("rekey aborted before modifying database: wal_checkpoint busy=%d; stop all running payhex processes and readers, then retry with the old key", busy)
		}
	}

	var count int
	err := s.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.Write(txCtx)
		rows, err := q.ListApplicationWebhookSecrets(txCtx)
		if err != nil {
			return err
		}
		now := kit.NowUTC()
		reEncrypt := func(aad, raw string) (string, error) {
			if strings.TrimSpace(raw) == "" {
				return "", nil
			}
			pt, err := kit.DecryptEnvelope(oldKey, aad, raw)
			if err != nil {
				return "", err
			}
			return kit.EncryptEnvelope(newKey, aad, pt)
		}
		for _, row := range rows {
			aad := "app:webhook_secret:" + row.ID
			curEnc, err := reEncrypt(aad, row.WebhookSecretEnc)
			if err != nil {
				return fmt.Errorf("rekey app %s webhook secret: %w", row.ID, err)
			}
			prevEnc, err := reEncrypt(aad, row.PrevWebhookSecretEnc)
			if err != nil {
				return fmt.Errorf("rekey app %s prev webhook secret: %w", row.ID, err)
			}
			if err := q.RekeyApplicationWebhookSecrets(txCtx, RekeyApplicationWebhookSecretsParams{
				WebhookSecretEnc:     curEnc,
				PrevWebhookSecretEnc: prevEnc,
				UpdatedAt:            now,
				ID:                   row.ID,
			}); err != nil {
				return err
			}
			count++
		}
		return s.AppendAudit(txCtx, "cli:rekey", "security.rekey", "system", "master_key", map[string]any{
			"reencrypted_apps": count,
		}, "")
	})
	if err != nil {
		return res, err
	}
	res.ReencryptedApps = count
	res.Committed = true
	if s.rekeyBeforePostCheckpoint != nil {
		s.rekeyBeforePostCheckpoint()
	}
	if s.dbPath == ":memory:" {
		res.WALTruncated = true
		return res, nil
	}
	var busy, logFrames, checkpointed int
	if err := s.Writer.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return res, fmt.Errorf("%w: %v", ErrRekeyCommittedWALBusy, err)
	}
	if busy != 0 {
		res.Busy = busy
		return res, fmt.Errorf("%w (busy=%d)", ErrRekeyCommittedWALBusy, busy)
	}
	res.WALTruncated = true
	return res, nil
}

func EncodeCursor(createdAt, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt + "|" + id))
}

func DecodeCursor(raw string) (string, string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return "", "", false
	}
	parts := strings.SplitN(string(b), "|", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}
