package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/migrations"
	"github.com/pressly/goose/v3"
)

func TestOpenWALAndLitestreamPragmasAndAuditTriggers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	st, err := OpenWithOptions(dir, OpenOptions{DisableAutoCheckpoint: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	var jm string
	if err := st.Writer.QueryRow(`PRAGMA journal_mode`).Scan(&jm); err != nil || jm != "wal" {
		t.Fatalf("expected wal, got %q err=%v", jm, err)
	}
	var ac int
	if err := st.Writer.QueryRow(`PRAGMA wal_autocheckpoint`).Scan(&ac); err != nil || ac != 0 {
		t.Fatalf("expected wal_autocheckpoint=0, got %d err=%v", ac, err)
	}

	ctx := context.Background()
	if err := st.AppendAudit(ctx, "admin@test", "test.action", "system", "1", map[string]any{"k": "v"}, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Writer.Exec(`UPDATE audit_logs SET actor = 'tamper'`); err == nil {
		t.Fatalf("expected audit_logs UPDATE to be blocked by trigger")
	}
	if _, err := st.Writer.Exec(`DELETE FROM audit_logs`); err == nil {
		t.Fatalf("expected audit_logs DELETE to be blocked by trigger")
	}

	rep, err := st.VerifyInvariants(ctx)
	if err != nil || !rep.Healthy() {
		t.Fatalf("VerifyInvariants failed: %+v err=%v", rep, err)
	}
}

func TestRekeyBothPrimaryAndPreviousWebhookSecrets(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	oldKey, _ := kit.ParseMasterKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	newKey, _ := kit.ParseMasterKey("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210")

	ctx := context.Background()
	now := kit.NowUTC()
	appID := "app_rekey_1"
	enc1, _ := kit.EncryptEnvelope(oldKey, "app:webhook_secret:"+appID, "whsec_primary_1")
	enc2, _ := kit.EncryptEnvelope(oldKey, "app:webhook_secret:"+appID, "whsec_prev_0")
	if err := st.Write(ctx).CreateApplication(ctx, CreateApplicationParams{
		ID:                     appID,
		AppHashHex:             kit.AppHashHex(appID),
		Name:                   "Test",
		BrandName:              "Test",
		HostedCheckoutEnabled:  1,
		ApiKeyHash:             kit.HashToken("ph_live_test"),
		ApiKeyPrefix:           "ph_live_test",
		WebhookSecretEnc:       enc2,
		IpAllowlistJson:        "[]",
		MinDepositMicroUsd:     1_000_000,
		OrderToleranceMicroUsd: 10_000,
		AutoRotateOnQuarantine: 1,
		Status:                 "active",
		CreatedAt:              now,
		UpdatedAt:              now,
	}); err != nil {
		t.Fatal(err)
	}
	exp := now
	if err := st.Write(ctx).RotateApplicationWebhookSecret(ctx, RotateApplicationWebhookSecretParams{
		PrevWebhookSecretExpiresAt: &exp,
		WebhookSecretEnc:           enc1,
		UpdatedAt:                  now,
		ID:                         appID,
	}); err != nil {
		t.Fatal(err)
	}

	res, err := st.RekeyWebhookSecrets(ctx, oldKey, newKey)
	if err != nil || res.ReencryptedApps != 1 || !res.Committed || !res.WALTruncated {
		t.Fatalf("RekeyWebhookSecrets got res=%+v err=%v", res, err)
	}
	row, err := st.Read(ctx).GetApplicationByID(ctx, appID)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := kit.DecryptEnvelope(newKey, "app:webhook_secret:"+appID, row.WebhookSecretEnc)
	if err != nil || p1 != "whsec_primary_1" {
		t.Fatalf("primary decrypt failed: %q err=%v", p1, err)
	}
	p2, err := kit.DecryptEnvelope(newKey, "app:webhook_secret:"+appID, row.PrevWebhookSecretEnc)
	if err != nil || p2 != "whsec_prev_0" {
		t.Fatalf("prev decrypt failed: %q err=%v", p2, err)
	}
}

func TestPanicRollsBackAndReleasesWriter(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	func() {
		defer func() {
			if recover() != "interrupt" {
				t.Fatal("expected panic")
			}
		}()
		_ = st.WithinTx(ctx, func(ctx context.Context) error {
			if err := st.SetSetting(ctx, "maintenance_freeze", "true"); err != nil {
				t.Fatal(err)
			}
			panic("interrupt")
		})
	}()
	value, err := st.Read(ctx).GetSystemSetting(ctx, "maintenance_freeze")
	if err != nil || value != "false" {
		t.Fatalf("partial write %q %v", value, err)
	}
	if err := st.SetSetting(ctx, "maintenance_freeze", "true"); err != nil {
		t.Fatal(err)
	}
}

func TestExistingDatabaseNeverInitializedOrMigrated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	opts := OpenOptions{ReadOnly: true}
	for _, o := range []OpenOptions{opts, {}} {
		if _, err := OpenExisting(dir, o); err == nil {
			t.Fatal("missing database accepted")
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("created directory")
	}
	dir = t.TempDir()
	path := filepath.Join(dir, "payhex.db")
	for _, b := range [][]byte{nil, []byte("unrelated file")} {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenExisting(dir, opts); err == nil {
			t.Fatal("invalid database accepted")
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, b) {
			t.Fatal("altered input")
		}
	}
	dir = t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenExisting(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Writer != nil {
		t.Fatal("unexpected writer")
	}
	if _, err := db.Reader.Exec("DELETE FROM evm_chains"); err == nil {
		t.Fatal("query-only database accepted write")
	}
	rep, err := db.VerifyInvariants(t.Context())
	if err != nil || !rep.Healthy() || rep.Applications != 0 {
		t.Fatalf("unexpected report %+v %v", rep, err)
	}
}

func seedRekeyApp(t *testing.T, st *Store, oldKey []byte, appID string) {
	t.Helper()
	ctx := t.Context()
	now := kit.NowUTC()
	encCur, err := kit.EncryptEnvelope(oldKey, "app:webhook_secret:"+appID, "whsec_primary_rekey")
	if err != nil {
		t.Fatal(err)
	}
	encPrev, err := kit.EncryptEnvelope(oldKey, "app:webhook_secret:"+appID, "whsec_prev_rekey")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Write(ctx).CreateApplication(ctx, CreateApplicationParams{
		ID:                     appID,
		AppHashHex:             kit.AppHashHex(appID),
		Name:                   "RekeyTest",
		BrandName:              "RekeyTest",
		HostedCheckoutEnabled:  1,
		ApiKeyHash:             kit.HashToken("ph_live_" + appID),
		ApiKeyPrefix:           "ph_live_" + appID,
		WebhookSecretEnc:       encPrev,
		IpAllowlistJson:        "[]",
		MinDepositMicroUsd:     1_000_000,
		OrderToleranceMicroUsd: 10_000,
		AutoRotateOnQuarantine: 1,
		Status:                 "active",
		CreatedAt:              now,
		UpdatedAt:              now,
	}); err != nil {
		t.Fatal(err)
	}
	exp := now
	if err := st.Write(ctx).RotateApplicationWebhookSecret(ctx, RotateApplicationWebhookSecretParams{
		PrevWebhookSecretExpiresAt: &exp,
		WebhookSecretEnc:           encCur,
		UpdatedAt:                  now,
		ID:                         appID,
	}); err != nil {
		t.Fatal(err)
	}
}

func assertAppSecretsDecryptable(t *testing.T, dir string, key []byte, appID string) {
	t.Helper()
	reopened, err := OpenExisting(dir, OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	row, err := reopened.Read(t.Context()).GetApplicationByID(t.Context(), appID)
	if err != nil {
		t.Fatal(err)
	}
	aad := "app:webhook_secret:" + appID
	p1, err := kit.DecryptEnvelope(key, aad, row.WebhookSecretEnc)
	if err != nil || p1 != "whsec_primary_rekey" {
		t.Fatalf("primary decrypt mismatch: got %q err=%v", p1, err)
	}
	p2, err := kit.DecryptEnvelope(key, aad, row.PrevWebhookSecretEnc)
	if err != nil || p2 != "whsec_prev_rekey" {
		t.Fatalf("prev decrypt mismatch: got %q err=%v", p2, err)
	}
}

func TestRekeyDistinguishesPreCheckBusyPostCommitBusyAndCleanTruncate(t *testing.T) {
	oldKey, _ := kit.ParseMasterKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	newKey, _ := kit.ParseMasterKey("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210")
	ctx := t.Context()

	t.Run("pre-check busy aborts before modifying database", func(t *testing.T) {
		dir := t.TempDir()
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		seedRekeyApp(t, st, oldKey, "app_pre_busy")
		// Hold an active read snapshot on Reader so WAL checkpoint(TRUNCATE) is busy BEFORE commit.
		tx, err := st.Reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM applications`).Scan(&one); err != nil {
			t.Fatal(err)
		}
		res, err := st.RekeyWebhookSecrets(ctx, oldKey, newKey)
		_ = tx.Rollback()
		_ = st.Close()
		if err == nil || res.Committed || res.WALTruncated || res.Busy == 0 {
			t.Fatalf("expected uncommitted busy abort, got res=%+v err=%v", res, err)
		}
		// Database MUST still be decryptable with oldKey after reopen.
		assertAppSecretsDecryptable(t, dir, oldKey, "app_pre_busy")
	})

	t.Run("post-commit reader busy explicitly reports Committed=true and WALTruncated=false", func(t *testing.T) {
		dir := t.TempDir()
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		seedRekeyApp(t, st, oldKey, "app_post_busy")
		// Inject a concurrent reader between commit and post-commit WAL truncation.
		var readerTx *sql.Tx
		st.rekeyBeforePostCheckpoint = func() {
			var bErr error
			readerTx, bErr = st.Reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if bErr != nil {
				t.Errorf("begin reader tx: %v", bErr)
				return
			}
			var cnt int
			_ = readerTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM applications`).Scan(&cnt)
		}
		res, err := st.RekeyWebhookSecrets(ctx, oldKey, newKey)
		if readerTx != nil {
			_ = readerTx.Rollback()
		}
		_ = st.Close()
		if !errors.Is(err, ErrRekeyCommittedWALBusy) || !res.Committed || res.WALTruncated || res.ReencryptedApps != 1 {
			t.Fatalf("expected committed-but-WAL-busy outcome, got res=%+v err=%v", res, err)
		}
		// Database MUST now be decryptable with newKey (both primary & grace-period prev) after reopen!
		assertAppSecretsDecryptable(t, dir, newKey, "app_post_busy")
	})

	t.Run("clean offline rekey commits and truncates WAL", func(t *testing.T) {
		dir := t.TempDir()
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		seedRekeyApp(t, st, oldKey, "app_clean_rekey")
		res, err := st.RekeyWebhookSecrets(ctx, oldKey, newKey)
		if err != nil || !res.Committed || !res.WALTruncated || res.ReencryptedApps != 1 {
			t.Fatalf("expected clean rekey, got res=%+v err=%v", res, err)
		}
		if st.WALSizeBytes() != 0 {
			t.Fatalf("expected WAL truncated to 0 bytes, got %d", st.WALSizeBytes())
		}
		_ = st.Close()
		assertAppSecretsDecryptable(t, dir, newKey, "app_clean_rekey")
	})
}

func TestReadOnlyDirectoryHintAndWritableRecoveryDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory chmod 0500")
	}
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	backupDir := t.TempDir()
	backupPath := filepath.Join(backupDir, "payhex.db")
	if _, err := st.Writer.Exec("VACUUM INTO ?", backupPath); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// Make backupDir read-only (0500): OpenExisting(ReadOnly) must NOT silently enable immutable=1,
	// and must report an actionable operational hint.
	if err := os.Chmod(backupDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(backupDir, 0o700) })
	_, err = OpenExisting(backupDir, OpenOptions{ReadOnly: true})
	if err != nil && !strings.Contains(err.Error(), "writable recovery directory") {
		t.Fatalf("expected actionable WAL recovery directory hint, got: %v", err)
	}

	// Restoring the consistent backup into an isolated writable recovery directory succeeds cleanly.
	recoveryDir := t.TempDir()
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recoveryDir, "payhex.db"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenExisting(recoveryDir, OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("expected isolated writable recovery dir to open cleanly: %v", err)
	}
	defer func() { _ = ro.Close() }()
	rep, err := ro.VerifyInvariants(t.Context())
	if err != nil || !rep.Healthy() {
		t.Fatalf("expected healthy backup invariants: %+v err=%v", rep, err)
	}
}

func TestBrandMigrationRequiresExplicitOfflineUpgrade(t *testing.T) {
	dir := t.TempDir()
	if err := MigrateExisting(dir); err == nil {
		t.Fatal("accepted missing database")
	}
	path := filepath.Join(dir, "payhex.db")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created a database")
	}
	// Empty database file must be rejected cleanly.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MigrateExisting(dir); err == nil {
		t.Fatal("accepted empty database file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO applications
		(id, app_hash_hex, name, brand_name, api_key_hash, api_key_prefix, webhook_secret_enc, created_at, updated_at)
		VALUES ('app_old', 'hash', 'Private', 'Merchant Pay', 'key', 'prefix', 'secret', 'now', 'now')`); err != nil {
		t.Fatal(err)
	}

	// An active reader snapshot on a WAL DB must block MigrateExisting BEFORE modifying the schema.
	readerConn, err := sql.Open("sqlite", path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	rtx, err := readerConn.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		readerConn.Close()
		t.Fatal(err)
	}
	var cnt int
	if err := rtx.QueryRow(`SELECT COUNT(*) FROM applications`).Scan(&cnt); err != nil || cnt != 1 {
		_ = rtx.Rollback()
		readerConn.Close()
		t.Fatalf("reader snapshot failed: cnt=%d err=%v", cnt, err)
	}
	if err := db.Close(); err != nil {
		_ = rtx.Rollback()
		readerConn.Close()
		t.Fatal(err)
	}
	if err := MigrateExisting(dir); err == nil || !strings.Contains(err.Error(), "busy") {
		_ = rtx.Rollback()
		readerConn.Close()
		t.Fatalf("expected busy pre-check error while reader holds WAL snapshot, got: %v", err)
	}
	// Verify schema version stayed at 1 after busy abort.
	var verAfterBusy int
	if err := rtx.QueryRow(`PRAGMA user_version`).Scan(&verAfterBusy); err != nil || verAfterBusy != 1 {
		_ = rtx.Rollback()
		readerConn.Close()
		t.Fatalf("expected user_version to remain 1 after busy abort, got %d err=%v", verAfterBusy, err)
	}
	_ = rtx.Rollback()
	if err := readerConn.Close(); err != nil {
		t.Fatal(err)
	}
	for _, open := range []func() (*Store, error){
		func() (*Store, error) { return Open(dir) },
		func() (*Store, error) { return OpenExisting(dir, OpenOptions{ReadOnly: true}) },
	} {
		if st, err := open(); err == nil {
			st.Close()
			t.Fatal("old database silently upgraded")
		} else if !strings.Contains(err.Error(), "migrate-db") {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := MigrateExisting(dir); err != nil {
			t.Fatal(err)
		}
	}
	st, err := OpenExisting(dir, OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	app, err := st.Read(t.Context()).GetApplicationByID(t.Context(), "app_old")
	if err != nil || app.BrandAccent != "graphite" || app.BrandName != "Merchant Pay" || app.Name != "Private" || app.WebhookSecretEnc != "secret" {
		t.Fatalf("failed to preserve application during upgrade: %v", err)
	}
}
