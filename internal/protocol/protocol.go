package protocol

import (
	"encoding/json"
	"time"
)

// HubStatus represents the lifecycle state of the managed agy --hub process.
type HubStatus string

const (
	StatusStopped  HubStatus = "stopped"
	StatusStarting HubStatus = "starting"
	StatusRunning  HubStatus = "running"
	StatusStopping HubStatus = "stopping"
	StatusUpdating HubStatus = "updating"
	StatusError    HubStatus = "error"
)

// AccessMode describes how clients reach a node's agy --hub UI.
type AccessMode string

const (
	AccessDirectLAN AccessMode = "lan_proxy"
	AccessTunnel    AccessMode = "tunnel"
)

// Message types exchanged between Server and Agent over WebSocket.
const (
	MsgRegister      = "register"
	MsgHeartbeat     = "heartbeat"
	MsgStatus        = "status"
	MsgLog           = "log"
	MsgCommand        = "command"
	MsgCommandResult  = "command_result"
	MsgSyncExtensions = "sync_extensions"
)

// Agent command actions issued by the Server.
const (
	ActionStart            = "start"
	ActionStop             = "stop"
	ActionRestart          = "restart"
	ActionUpdate           = "update"
	ActionGetLogs          = "get_logs"
	ActionUpdateConfig     = "update_config"
	ActionIssueProxyTicket = "issue_proxy_ticket"
)

// UI WebSocket event types pushed from Server to Web UI clients.
const (
	EventNodesSnapshot = "nodes_snapshot"
	EventNodeUpdated   = "node_updated"
	EventNodeRemoved       = "node_removed"
	EventNodeLog           = "node_log"
	EventExtensionsUpdated = "extensions_updated"
)

// NodeInfo holds public metadata and current status for a managed host node.
// Note: the raw hub authentication token (#t=...) is intentionally excluded from
// NodeInfo so it is never leaked in node list APIs or broadcast snapshots.
type NodeInfo struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Hostname        string     `json:"hostname"`
	OS              string     `json:"os"`
	Arch            string     `json:"arch"`
	AgentVersion    string     `json:"agentVersion"`
	Online          bool       `json:"online"`
	LastSeen        time.Time  `json:"lastSeen"`
	Status          HubStatus  `json:"status"`
	ServerVersion   string     `json:"serverVersion,omitempty"`
	CLIVersion      string     `json:"cliVersion,omitempty"`
	HubPort         int        `json:"hubPort"`
	ProxyPort       int        `json:"proxyPort"`
	ProxyHost       string     `json:"proxyHost,omitempty"`
	ProxyScheme     string     `json:"proxyScheme,omitempty"`
	TunnelPort      int        `json:"tunnelPort,omitempty"`
	TunnelConnected bool       `json:"tunnelConnected"`
	WorkDir         string     `json:"workDir,omitempty"`
	AutoStart       bool       `json:"autoStart"`
	AutoRestart     bool       `json:"autoRestart"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	LastError       string     `json:"lastError,omitempty"`
	HasHubToken     bool       `json:"hasHubToken"`
	AccessMode      AccessMode `json:"accessMode"`
}

// NodeConfigPatch carries optional node configuration updates sent from the UI/Server to an Agent.
type NodeConfigPatch struct {
	Name        *string     `json:"name,omitempty"`
	WorkDir     *string     `json:"workDir,omitempty"`
	HubPort     *int        `json:"hubPort,omitempty"`
	ProxyPort   *int        `json:"proxyPort,omitempty"`
	ProxyHost   *string     `json:"proxyHost,omitempty"`
	AutoStart   *bool       `json:"autoStart,omitempty"`
	AutoRestart *bool       `json:"autoRestart,omitempty"`
	AccessMode  *AccessMode `json:"accessMode,omitempty"`
}

// LogEntry represents a single sanitized line of stdout/stderr from agy.
type LogEntry struct {
	Seq       int64     `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Stream    string    `json:"stream"`
	Line      string    `json:"line"`
}

// Message is the WebSocket envelope for Server <-> Agent communication.
type Message struct {
	Type      string          `json:"type"`
	RequestID string          `json:"requestId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// RegisterPayload is sent by an Agent immediately after connecting to the Server.
type RegisterPayload struct {
	Node     NodeInfo `json:"node"`
	HubToken string   `json:"hubToken,omitempty"`
}

// StatusPayload is sent on heartbeats and state transitions.
type StatusPayload struct {
	Node     NodeInfo `json:"node"`
	HubToken string   `json:"hubToken,omitempty"`
}

// LogPayload streams a single log line from an Agent to the Server.
type LogPayload struct {
	NodeID string   `json:"nodeId"`
	Entry  LogEntry `json:"entry"`
}

// CommandPayload is sent by the Server to instruct an Agent to execute an action.
type CommandPayload struct {
	Action string           `json:"action"`
	Config *NodeConfigPatch `json:"config,omitempty"`
}

// CommandResultPayload is returned by an Agent in response to CommandPayload.
type CommandResultPayload struct {
	OK          bool       `json:"ok"`
	Error       string     `json:"error,omitempty"`
	Node        *NodeInfo  `json:"node,omitempty"`
	HubToken    string     `json:"hubToken,omitempty"`
	ProxyTicket string     `json:"proxyTicket,omitempty"`
	Logs        []LogEntry `json:"logs,omitempty"`
}

// UIEvent is broadcast from the Server to connected Web UI clients.
type UIEvent struct {
	Type       string            `json:"type"`
	NodeID     string            `json:"nodeId,omitempty"`
	Node       *NodeInfo         `json:"node,omitempty"`
	Nodes      []NodeInfo        `json:"nodes,omitempty"`
	Log        *LogEntry         `json:"log,omitempty"`
	Extensions *ExtensionsConfig `json:"extensions,omitempty"`
}

// EncodeMessage marshals a typed payload into a WebSocket Message envelope.
func EncodeMessage(msgType, requestID string, payload any) (Message, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Message{}, err
		}
		raw = b
	}
	return Message{
		Type:      msgType,
		RequestID: requestID,
		Payload:   raw,
	}, nil
}
