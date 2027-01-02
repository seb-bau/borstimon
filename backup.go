package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

var backupID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-(auto|manual)$`)
var restoreName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

type backupStore struct {
	dir, state, dsn string
}

type backupRecord struct {
	ID        string    `json:"id"`
	Created   time.Time `json:"created"`
	Size      int64     `json:"size"`
	Automatic bool      `json:"automatic"`
	Complete  bool      `json:"complete"`
}

type backupManifest struct {
	backupRecord
	DumpHash    string
	PrivateHash string
}

type backupSecrets struct {
	Key         []byte
	Environment map[string]string
}

func (b backupStore) private(id string) string {
	return filepath.Join(b.state, "backup-keys", id+".json")
}

func (b backupStore) postgres(ctx context.Context, tool, database string, args ...string) (*exec.Cmd, error) {
	cfg, err := pq.NewConfig(b.dsn)
	if err != nil || len(cfg.Multi) > 0 || cfg.SSLInline || cfg.Hostaddr.IsValid() || cfg.Database == "" {
		return nil, errors.New("PostgreSQL-Verbindung für die Sicherung nicht unterstützt")
	}
	if database == "" {
		database = cfg.Database
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "PGCONNECT_TIMEOUT=5",
		"PGHOST=" + cfg.Host, "PGPORT=" + strconv.Itoa(int(cfg.Port)), "PGUSER=" + cfg.User,
		"PGDATABASE=" + database, "PGSSLMODE=" + string(cfg.SSLMode),
	}
	for name, value := range map[string]string{"PGPASSWORD": cfg.Password, "PGPASSFILE": cfg.Passfile, "PGSSLCERT": cfg.SSLCert, "PGSSLKEY": cfg.SSLKey, "PGSSLROOTCERT": cfg.SSLRootCert} {
		if value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Stderr = os.Stderr
	return cmd, nil
}

func backupDigest(reader io.Reader) (string, int64, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, reader)
	return fmt.Sprintf("%x", hash.Sum(nil)), size, err
}

func (b backupStore) manifest(id string) (backupManifest, error) {
	var m backupManifest
	if b.dir == "" || b.state == "" || !backupID.MatchString(id) {
		return m, errors.New("ungültige Sicherungskennung")
	}
	raw, err := os.ReadFile(filepath.Join(b.dir, id, "manifest.json"))
	if err != nil {
		return m, err
	}
	if json.Unmarshal(raw, &m) != nil || m.ID != id || m.Size <= 0 || m.Created.IsZero() || m.Automatic != strings.HasSuffix(id, "-auto") {
		return m, errors.New("ungültige Sicherungsmetadaten")
	}
	return m, nil
}

func (b backupStore) inventory() ([]backupRecord, error) {
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		return nil, err
	}
	list := []backupRecord{}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !backupID.MatchString(id) {
			continue
		}
		m, err := b.manifest(id)
		if err != nil {
			list = append(list, backupRecord{ID: id})
			continue
		}
		info, dumpErr := os.Lstat(filepath.Join(b.dir, id, "database.dump"))
		private, keyErr := os.Lstat(b.private(id))
		m.Complete = dumpErr == nil && keyErr == nil && info.Mode().IsRegular() && private.Mode().IsRegular() && info.Size() == m.Size
		list = append(list, m.backupRecord)
	}
	slices.Reverse(list)
	return list, nil
}

func (b backupStore) create(ctx context.Context, key []byte, now time.Time, automatic bool) (string, error) {
	if b.dir == "" || b.state == "" || len(key) != 32 {
		return "", errors.New("Sicherung nicht konfiguriert")
	}
	id := now.UTC().Format("20060102T150405Z")
	if automatic {
		id += "-auto"
	} else {
		id += "-manual"
	}
	for _, dir := range []string{b.dir, filepath.Dir(b.private(id))} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return "", errors.New("Sicherungsverzeichnis benötigt Modus 0700")
		}
	}
	staging, err := os.MkdirTemp(b.dir, ".running-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	dump, err := os.OpenFile(filepath.Join(staging, "database.dump"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	cmd, err := b.postgres(ctx, "pg_dump", "", "--no-password", "--format=custom", "--exclude-table-data=public.sessions")
	if err != nil {
		dump.Close()
		return "", err
	}
	hash := sha256.New()
	cmd.Stdout = io.MultiWriter(dump, hash)
	if err = cmd.Run(); err == nil {
		err = dump.Sync()
	}
	info, statErr := dump.Stat()
	closeErr := dump.Close()
	if err = errors.Join(err, statErr, closeErr); err != nil {
		return "", err
	}
	if info.Size() == 0 {
		return "", errors.New("leere Datenbanksicherung")
	}
	private := backupSecrets{Key: key, Environment: map[string]string{}}
	for _, name := range []string{"BORSTIMON_DSN", "BORSTIMON_WEB", "BORSTIMON_DHCP_LEASES", "BORSTIMON_BACKUP_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			private.Environment[name] = value
		}
	}
	secret, err := json.Marshal(private)
	if err != nil {
		return "", err
	}
	m := backupManifest{backupRecord{ID: id, Created: now, Automatic: automatic, Size: info.Size()}, fmt.Sprintf("%x", hash.Sum(nil)), fmt.Sprintf("%x", sha256.Sum256(secret))}
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(staging, "manifest.json"), raw, 0600); err != nil {
		return "", err
	}
	file, err := os.OpenFile(b.private(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	if _, err = file.Write(secret); err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err == nil {
		err = os.Rename(staging, filepath.Join(b.dir, id))
	}
	if err != nil {
		os.Remove(b.private(id))
		return "", err
	}
	return id, nil
}

func (b backupStore) prune(automatic bool, keep int) error {
	items, err := b.inventory()
	if err != nil {
		return err
	}
	for _, item := range items {
		if !item.Complete || item.Automatic != automatic {
			continue
		}
		if keep > 0 {
			keep--
			continue
		}
		dir := filepath.Join(b.dir, item.ID)
		for _, file := range []string{filepath.Join(dir, "database.dump"), filepath.Join(dir, "manifest.json"), dir, b.private(item.ID)} {
			if err = os.Remove(file); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b backupStore) verify(id string) (backupSecrets, error) {
	var private backupSecrets
	m, err := b.manifest(id)
	if err != nil {
		return private, err
	}
	secret, err := os.ReadFile(b.private(id))
	if err != nil {
		return private, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(secret)) != m.PrivateHash || json.Unmarshal(secret, &private) != nil || len(private.Key) != 32 {
		return private, errors.New("Schlüsseldatei passt nicht zur Sicherung")
	}
	dump, err := os.Open(filepath.Join(b.dir, id, "database.dump"))
	if err != nil {
		return private, err
	}
	defer dump.Close()
	digest, size, err := backupDigest(dump)
	if err != nil {
		return private, err
	}
	if size != m.Size || digest != m.DumpHash {
		return private, errors.New("Prüfsumme der Datenbanksicherung stimmt nicht")
	}
	return private, nil
}

func (b backupStore) restore(ctx context.Context, id, target, destination string) error {
	cfg, err := pq.NewConfig(b.dsn)
	if err != nil || !restoreName.MatchString(target) || target == cfg.Database || target == "postgres" || target == "template0" || target == "template1" || !filepath.IsAbs(destination) {
		return errors.New("neue Zieldatenbank und absolutes Zielverzeichnis angeben")
	}
	private, err := b.verify(id)
	if err != nil {
		return err
	}
	cfg.Database = target
	connector, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	var empty bool
	err = db.QueryRowContext(ctx, `SELECT current_database()=$1 AND NOT EXISTS (
 SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema')`, target).Scan(&empty)
	if err != nil {
		return err
	}
	if !empty {
		return errors.New("Zieldatenbank muss leer sein")
	}
	cmd, err := b.postgres(ctx, "pg_restore", target, "--no-password", "--exit-on-error", "--single-transaction", "--no-owner", "--no-privileges", "--dbname="+target, filepath.Join(b.dir, id, "database.dump"))
	if err != nil {
		return err
	}
	if err = os.Mkdir(destination, 0700); err != nil {
		return err
	}
	prepared := false
	defer func() {
		if !prepared {
			os.Remove(filepath.Join(destination, "environment.json"))
			os.Remove(filepath.Join(destination, "snmp.key"))
			os.Remove(destination)
		}
	}()
	settings, err := json.MarshalIndent(private.Environment, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(destination, "environment.json"), settings, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(destination, "snmp.key"), private.Key, 0600); err != nil {
		return err
	}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("Wiederherstellung fehlgeschlagen: %w", err)
	}
	prepared = true
	_, err = db.ExecContext(ctx, `BEGIN;
 DELETE FROM sessions;
 DELETE FROM alert_inputs;
 UPDATE alert_events SET delivery='cancelled' WHERE delivery='pending';
 UPDATE ping_sensors SET busy_until='-infinity',next_run=now();
 UPDATE snmp_sensors SET busy_until='-infinity',next_run=now(),baseline=NULL;
 COMMIT;`)
	return err
}
