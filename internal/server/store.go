package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agyhub/internal/protocol"
)

// AuditLogEntry records an administrative or lifecycle event for operational auditing.
type AuditLogEntry struct {
	ID        int64     `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	NodeID    string    `json:"nodeId,omitempty"`
	NodeName  string    `json:"nodeName,omitempty"`
	OK        bool      `json:"ok"`
	Detail    string    `json:"detail,omitempty"`
}

// NodeStore persists known node metadata across server restarts.
type NodeStore interface {
	LoadAll() ([]protocol.NodeInfo, error)
	SaveAll([]protocol.NodeInfo) error
}

// AuditStore persists and queries operational audit logs.
type AuditStore interface {
	AppendAudit(entry AuditLogEntry) error
	ListAudit(limit int, nodeID string) ([]AuditLogEntry, error)
}

// ExtensionsStore persists the global AgyHub page extensions configuration.
type ExtensionsStore interface {
	LoadExtensionsConfig() (protocol.ExtensionsConfig, bool, error)
	SaveExtensionsConfig(cfg protocol.ExtensionsConfig) error
}

// JSONStore persists node metadata to a JSON file using atomic temp-file writes.
type JSONStore struct {
	mu   sync.Mutex
	path string
}

// NewJSONStore creates a JSON-backed NodeStore at <dataDir>/nodes.json.
func NewJSONStore(dataDir string) (*JSONStore, error) {
	if dataDir == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	return &JSONStore{
		path: filepath.Join(dataDir, "nodes.json"),
	}, nil
}

// LoadAll reads saved node records, returning an empty slice if none exist yet.
func (s *JSONStore) LoadAll() ([]protocol.NodeInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var nodes []protocol.NodeInfo
	if err := json.Unmarshal(b, &nodes); err != nil {
		return nil, err
	}
	// On fresh server boot, all previously known nodes start offline until they reconnect.
	for i := range nodes {
		nodes[i].Online = false
		nodes[i].HasHubToken = false
		nodes[i].TunnelConnected = false
		if nodes[i].Status == protocol.StatusRunning || nodes[i].Status == protocol.StatusStarting || nodes[i].Status == protocol.StatusStopping {
			nodes[i].Status = protocol.StatusStopped
		}
	}
	return nodes, nil
}

// SaveAll atomically writes the node list to disk.
func (s *JSONStore) SaveAll(nodes []protocol.NodeInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(nodes, "", "  ")
	if err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, "nodes.json.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmpFile.Write(b); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
