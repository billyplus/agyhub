package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"agyhub/internal/protocol"
)

// SQLiteStore persists node metadata (including allocated tunnel ports) and
// operational audit logs in a pure-Go SQLite database (<dataDir>/agyhub.db).
type SQLiteStore struct {
	mu   sync.Mutex
	db   *sql.DB
	path string
}

// NewSQLiteStore opens or creates <dataDir>/agyhub.db, runs schema migrations,
// and imports legacy nodes.json records on first run if present.
func NewSQLiteStore(dataDir string) (*SQLiteStore, error) {
	if dataDir == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dataDir, "agyhub.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	// Single connection eliminates SQLITE_BUSY write contention across goroutines.
	db.SetMaxOpenConns(1)

	store := &SQLiteStore{
		db:   db,
		path: dbPath,
	}
	if err := store.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0o600)
	if err := store.migrateFromJSON(filepath.Join(dataDir, "nodes.json")); err != nil {
		log.Printf("[server] warning: migrate nodes.json failed: %v", err)
	}
	return store, nil
}

// Close closes the underlying SQLite database handle.
func (s *SQLiteStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

func (s *SQLiteStore) initSchema() error {
	pragmas := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA synchronous = NORMAL;`,
	}
	for _, p := range pragmas {
		if _, err := s.db.Exec(p); err != nil {
			return fmt.Errorf("sqlite pragma %q: %w", p, err)
		}
	}

	const ddl = `
CREATE TABLE IF NOT EXISTS nodes (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	hostname TEXT NOT NULL DEFAULT '',
	os TEXT NOT NULL DEFAULT '',
	arch TEXT NOT NULL DEFAULT '',
	agent_version TEXT NOT NULL DEFAULT '',
	last_seen TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'stopped',
	server_version TEXT NOT NULL DEFAULT '',
	cli_version TEXT NOT NULL DEFAULT '',
	hub_port INTEGER NOT NULL DEFAULT 18318,
	proxy_port INTEGER NOT NULL DEFAULT 18319,
	proxy_host TEXT NOT NULL DEFAULT '',
	tunnel_port INTEGER NOT NULL DEFAULT 0,
	work_dir TEXT NOT NULL DEFAULT '',
	auto_start INTEGER NOT NULL DEFAULT 0,
	auto_restart INTEGER NOT NULL DEFAULT 1,
	started_at TEXT,
	last_error TEXT NOT NULL DEFAULT '',
	access_mode TEXT NOT NULL DEFAULT 'lan_proxy',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	timestamp TEXT NOT NULL,
	actor TEXT NOT NULL,
	action TEXT NOT NULL,
	node_id TEXT NOT NULL DEFAULT '',
	node_name TEXT NOT NULL DEFAULT '',
	ok INTEGER NOT NULL DEFAULT 1,
	detail TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_ts ON audit_logs(id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_node ON audit_logs(node_id, id DESC);

CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`

	if _, err := s.db.Exec(ddl); err != nil {
		return fmt.Errorf("init sqlite schema: %w", err)
	}
	return nil
}

func (s *SQLiteStore) migrateFromJSON(jsonPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}

	var migrated string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'migrated_nodes_json'`).Scan(&migrated)
	if err == nil && migrated == "1" {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nodes`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		_, _ = s.db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('migrated_nodes_json', '1')`)
		return nil
	}

	b, err := os.ReadFile(jsonPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var nodes []protocol.NodeInfo
	if err := json.Unmarshal(b, &nodes); err != nil {
		return err
	}
	if err := s.saveAllLocked(nodes); err != nil {
		return err
	}
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('migrated_nodes_json', '1')`)
	if len(nodes) > 0 {
		log.Printf("[server] migrated %d node(s) from %s to SQLite (%s)", len(nodes), jsonPath, s.path)
	}
	return nil
}

// LoadAll returns all saved nodes from SQLite, resetting volatile runtime flags for fresh boot.
func (s *SQLiteStore) LoadAll() ([]protocol.NodeInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, nil
	}

	rows, err := s.db.Query(`
SELECT
	id, name, hostname, os, arch, agent_version, last_seen, status,
	server_version, cli_version, hub_port, proxy_port, proxy_host,
	tunnel_port, work_dir, auto_start, auto_restart, started_at,
	last_error, access_mode
FROM nodes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []protocol.NodeInfo
	for rows.Next() {
		var (
			n           protocol.NodeInfo
			lastSeenStr string
			statusStr   string
			autoStart   int
			autoRestart int
			startedAtNS sql.NullString
			accessMode  string
		)
		if err := rows.Scan(
			&n.ID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.AgentVersion,
			&lastSeenStr, &statusStr, &n.ServerVersion, &n.CLIVersion,
			&n.HubPort, &n.ProxyPort, &n.ProxyHost, &n.TunnelPort,
			&n.WorkDir, &autoStart, &autoRestart, &startedAtNS,
			&n.LastError, &accessMode,
		); err != nil {
			return nil, err
		}
		if t, err := time.Parse(time.RFC3339Nano, lastSeenStr); err == nil {
			n.LastSeen = t
		}
		n.Status = protocol.HubStatus(statusStr)
		n.AutoStart = autoStart != 0
		n.AutoRestart = autoRestart != 0
		if startedAtNS.Valid && startedAtNS.String != "" {
			if t, err := time.Parse(time.RFC3339Nano, startedAtNS.String); err == nil {
				n.StartedAt = &t
			}
		}
		if accessMode == "" {
			n.AccessMode = protocol.AccessDirectLAN
		} else {
			n.AccessMode = protocol.AccessMode(accessMode)
		}

		// Reset volatile connection state on server startup.
		n.Online = false
		n.HasHubToken = false
		n.TunnelConnected = false
		if n.Status == protocol.StatusRunning || n.Status == protocol.StatusStarting || n.Status == protocol.StatusStopping {
			n.Status = protocol.StatusStopped
		}
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

// SaveAll synchronizes the nodes table with the given node slice inside a transaction.
func (s *SQLiteStore) SaveAll(nodes []protocol.NodeInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveAllLocked(nodes)
}

func (s *SQLiteStore) saveAllLocked(nodes []protocol.NodeInfo) error {
	if s.db == nil {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	upsertStmt, err := tx.Prepare(`
INSERT INTO nodes (
	id, name, hostname, os, arch, agent_version, last_seen, status,
	server_version, cli_version, hub_port, proxy_port, proxy_host,
	tunnel_port, work_dir, auto_start, auto_restart, started_at,
	last_error, access_mode, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	hostname = excluded.hostname,
	os = excluded.os,
	arch = excluded.arch,
	agent_version = excluded.agent_version,
	last_seen = excluded.last_seen,
	status = excluded.status,
	server_version = excluded.server_version,
	cli_version = excluded.cli_version,
	hub_port = excluded.hub_port,
	proxy_port = excluded.proxy_port,
	proxy_host = excluded.proxy_host,
	tunnel_port = excluded.tunnel_port,
	work_dir = excluded.work_dir,
	auto_start = excluded.auto_start,
	auto_restart = excluded.auto_restart,
	started_at = excluded.started_at,
	last_error = excluded.last_error,
	access_mode = excluded.access_mode,
	updated_at = excluded.updated_at`)
	if err != nil {
		return err
	}
	defer upsertStmt.Close()

	keepIDs := make(map[string]struct{}, len(nodes))
	for _, n := range nodes {
		keepIDs[n.ID] = struct{}{}
		lastSeen := n.LastSeen
		if lastSeen.IsZero() {
			lastSeen = time.Now().UTC()
		}
		var startedAt any
		if n.StartedAt != nil && !n.StartedAt.IsZero() {
			startedAt = n.StartedAt.UTC().Format(time.RFC3339Nano)
		}
		accessMode := string(n.AccessMode)
		if accessMode == "" {
			accessMode = string(protocol.AccessDirectLAN)
		}
		if _, err := upsertStmt.Exec(
			n.ID, n.Name, n.Hostname, n.OS, n.Arch, n.AgentVersion,
			lastSeen.UTC().Format(time.RFC3339Nano), string(n.Status),
			n.ServerVersion, n.CLIVersion, n.HubPort, n.ProxyPort, n.ProxyHost,
			n.TunnelPort, n.WorkDir, boolToInt(n.AutoStart), boolToInt(n.AutoRestart),
			startedAt, n.LastError, accessMode, now, now,
		); err != nil {
			return err
		}
	}

	if len(keepIDs) == 0 {
		if _, err := tx.Exec(`DELETE FROM nodes`); err != nil {
			return err
		}
	} else {
		placeholders := strings.Repeat("?,", len(keepIDs))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(keepIDs))
		for id := range keepIDs {
			args = append(args, id)
		}
		if _, err := tx.Exec(`DELETE FROM nodes WHERE id NOT IN (`+placeholders+`)`, args...); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// AppendAudit records a single audit log entry in SQLite.
func (s *SQLiteStore) AppendAudit(entry AuditLogEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	ts := entry.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	actor := entry.Actor
	if actor == "" {
		actor = "system"
	}
	_, err := s.db.Exec(
		`INSERT INTO audit_logs (timestamp, actor, action, node_id, node_name, ok, detail) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ts.UTC().Format(time.RFC3339Nano),
		actor,
		entry.Action,
		entry.NodeID,
		entry.NodeName,
		boolToInt(entry.OK),
		entry.Detail,
	)
	return err
}

// ListAudit returns the most recent audit log entries (optionally filtered by nodeID).
func (s *SQLiteStore) ListAudit(limit int, nodeID string) ([]AuditLogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(nodeID) != "" {
		rows, err = s.db.Query(
			`SELECT id, timestamp, actor, action, node_id, node_name, ok, detail FROM audit_logs WHERE node_id = ? ORDER BY id DESC LIMIT ?`,
			strings.TrimSpace(nodeID), limit,
		)
	} else {
		rows, err = s.db.Query(
			`SELECT id, timestamp, actor, action, node_id, node_name, ok, detail FROM audit_logs ORDER BY id DESC LIMIT ?`,
			limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AuditLogEntry
	for rows.Next() {
		var (
			e     AuditLogEntry
			tsStr string
			okInt int
		)
		if err := rows.Scan(&e.ID, &tsStr, &e.Actor, &e.Action, &e.NodeID, &e.NodeName, &okInt, &e.Detail); err != nil {
			return nil, err
		}
		if t, err := time.Parse(time.RFC3339Nano, tsStr); err == nil {
			e.Timestamp = t
		}
		e.OK = okInt != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// LoadExtensionsConfig loads the persisted page extensions configuration from the meta table.
func (s *SQLiteStore) LoadExtensionsConfig() (protocol.ExtensionsConfig, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return protocol.ExtensionsConfig{}, false, nil
	}
	var raw string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'extensions_config'`).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return protocol.ExtensionsConfig{}, false, nil
		}
		return protocol.ExtensionsConfig{}, false, err
	}
	var cfg protocol.ExtensionsConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return protocol.ExtensionsConfig{}, false, err
	}
	return protocol.NormalizeExtensionsConfig(cfg), true, nil
}

// SaveExtensionsConfig persists the global page extensions configuration in the meta table.
func (s *SQLiteStore) SaveExtensionsConfig(cfg protocol.ExtensionsConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	b, err := json.Marshal(protocol.NormalizeExtensionsConfig(cfg))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT OR REPLACE INTO meta (key, value) VALUES ('extensions_config', ?)`,
		string(b),
	)
	return err
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
