// Package rexplugin speaks the Rex block plugin protocol.
//
// The protocol is not documented. The shapes here were read off a
// Rex 1.1.0-preview.2 server (API revision 64); testdata holds its messages.
package rexplugin

import (
	"encoding/json"
	"fmt"
)

// APIRevision is the Rex API revision this package was written against.
const APIRevision = 64

// Size is a terminal size in cells, with the size of one cell in pixels.
type Size struct {
	Columns    int `json:"columns"`
	Rows       int `json:"rows"`
	CellWidth  int `json:"cell_width"`
	CellHeight int `json:"cell_height"`
}

// A Message is one line that the host sent on the control pipe.
type Message interface{ hostMessage() }

// Request is the part of a host message that must get a reply.
type Request struct {
	ID        uint64 `json:"id"`
	TimeoutMS int    `json:"timeout_ms"`
}

// Hello is the first message of the host.
type Hello struct {
	APIRevision  int             `json:"api_revision"`
	RexVersion   string          `json:"rex_version"`
	Name         string          `json:"name"`
	StateDir     string          `json:"state_dir"`
	ScratchDir   string          `json:"scratch_dir"`
	HostID       string          `json:"host_id"`
	Settings     json.RawMessage `json:"settings"`
	DataEndpoint string          `json:"data_endpoint"` // a Unix socket path
}

// BlockCreate asks for a new block, and as block.restore for one that the
// server held before it or the plugin restarted.
type BlockCreate struct {
	Request
	Type      string          `json:"type"`
	SessionID string          `json:"session_id"`
	BlockID   string          `json:"block_id"`
	Creator   string          `json:"creator"`
	Flavor    string          `json:"flavor"` // short name, without the creator
	Options   json.RawMessage `json:"options"`
}

// BlockSnapshot asks the plugin to save a block's state into Dir.
type BlockSnapshot struct {
	Request
	BlockID string `json:"block_id"`
	Dir     string `json:"dir"`
}

// BlockCall runs one of the methods that the block's flavor lists. The reply's
// result is the method's.
type BlockCall struct {
	Request
	BlockID string          `json:"block_id"`
	Method  string          `json:"method"`
	Args    json.RawMessage `json:"args"`
}

// BlockClose removes a block.
type BlockClose struct {
	Request
	BlockID string `json:"block_id"`
}

// BlockEvent tells the plugin about a change. The host restarts a plugin that
// does not acknowledge each one.
type BlockEvent struct {
	BlockID string          `json:"block_id"`
	Seq     uint64          `json:"seq"`
	Event   json.RawMessage `json:"event"`
}

// TerminalOpen asks the plugin to connect a block's terminal stream.
type TerminalOpen struct {
	Request
	BlockID  string   `json:"block_id"`
	StreamID uint64   `json:"stream_id"`
	Token    string   `json:"token"` // 16 bytes, base64url without padding
	Size     Size     `json:"size"`
	Env      []string `json:"env"`
}

// DataCancel ends a stream from the host's side.
type DataCancel struct {
	BlockID  string `json:"block_id"`
	StreamID uint64 `json:"stream_id"`
	Cause    string `json:"cause"`
}

// Ping asks whether the plugin still answers.
type Ping struct{ Request }

// Stopping warns that the server is about to stop.
type Stopping struct {
	Reason string `json:"reason"`
}

// Shutdown asks the plugin to say bye and exit.
type Shutdown struct {
	GraceMS int `json:"grace_ms"`
}

// Unsupported is a message of a type that this package does not handle.
// Its ID is zero when the host expects no reply.
type Unsupported struct {
	Request
	Type string `json:"type"`
}

func (Hello) hostMessage()         {}
func (BlockCreate) hostMessage()   {}
func (BlockSnapshot) hostMessage() {}
func (BlockClose) hostMessage()    {}
func (BlockCall) hostMessage()     {}
func (BlockEvent) hostMessage()    {}
func (TerminalOpen) hostMessage()  {}
func (DataCancel) hostMessage()    {}
func (Ping) hostMessage()          {}
func (Stopping) hostMessage()      {}
func (Shutdown) hostMessage()      {}
func (Unsupported) hostMessage()   {}

// Decode turns one control line into a typed message.
func Decode(line []byte) (Message, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, fmt.Errorf("decode control message: %w", err)
	}
	switch head.Type {
	case "hello":
		return decodeAs[Hello](line)
	case "block.create", "block.restore":
		return decodeAs[BlockCreate](line)
	case "block.snapshot":
		return decodeAs[BlockSnapshot](line)
	case "block.call":
		return decodeAs[BlockCall](line)
	case "block.close":
		return decodeAs[BlockClose](line)
	case "block.event":
		return decodeAs[BlockEvent](line)
	case "terminal.open":
		return decodeAs[TerminalOpen](line)
	case "data.cancel":
		return decodeAs[DataCancel](line)
	case "ping":
		return decodeAs[Ping](line)
	case "stopping":
		return decodeAs[Stopping](line)
	case "shutdown":
		return decodeAs[Shutdown](line)
	default:
		return decodeAs[Unsupported](line)
	}
}

func decodeAs[M Message](line []byte) (Message, error) {
	var m M
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, fmt.Errorf("decode %T: %w", m, err)
	}
	return m, nil
}

// Creator is a family of block flavors that the plugin offers.
type Creator struct {
	Name        string   `json:"name"` // two or more dot-separated labels
	Title       string   `json:"title"`
	Description string   `json:"description"`
	API         *API     `json:"api,omitempty"`
	Flavors     []Flavor `json:"flavors"`
}

// Flavor is one kind of block. Its full name is "<creator>.<name>".
type Flavor struct {
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	UI            []string        `json:"ui"`
	OptionsSchema json.RawMessage `json:"options_schema"`
	Methods       []string        `json:"methods,omitempty"` // names in the creator's API
}

// API is what the blocks of a creator offer to others.
type API struct {
	Methods map[string]Method `json:"methods"`
}

// Method is a block method, called as "<creator>.<name>".
type Method struct {
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema"`
}

// The messages that the plugin sends.
type (
	welcome struct {
		Type        string    `json:"type"`
		APIRevision int       `json:"api_revision"`
		Version     string    `json:"version"`
		Creators    []Creator `json:"creators"`
	}
	reply struct {
		Type   string      `json:"type"`
		ID     uint64      `json:"id"`
		Result any         `json:"result,omitempty"`
		Error  *replyError `json:"error,omitempty"`
	}
	replyError struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	ack struct {
		Type    string `json:"type"`
		BlockID string `json:"block_id"`
		Seq     uint64 `json:"seq"`
	}
	bye struct {
		Type string `json:"type"`
	}
)

// Error codes that Rex accepts in a reply.
const (
	codeConflict    = "conflict"
	codeNotFound    = "not_found"
	codeUnsupported = "unsupported"
	codeInternal    = "internal"
)
