// Package store provides SQLite-backed persistence for sessions and messages.
// Uses ncruces/go-sqlite3 — pure Go, CGO_ENABLED=0 compatible.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/terminus-io/hermitcrab/internal/llm"
)

// Store wraps a SQLite connection for session + message persistence.
type Store struct {
	mu sync.Mutex
	db *sqlite3.Conn
}

// Open creates or opens the SQLite database at the given path.
func Open(path string) (*Store, error) {
	db, err := sqlite3.Open(path)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	db.Exec(`PRAGMA journal_mode=WAL`)
	db.Exec(`PRAGMA busy_timeout=5000`)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	return s.db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, created_at INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL,
			role TEXT NOT NULL, content TEXT DEFAULT '', tool_calls TEXT DEFAULT '[]',
			created_at INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS idx_msgs_session ON messages(session_id, id);
	`)
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

func (s *Store) SaveSession(ctx context.Context, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stmt, _, err := s.db.Prepare(`INSERT OR IGNORE INTO sessions(id, created_at) VALUES(?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	stmt.BindText(1, sessionID)
	stmt.BindInt64(2, time.Now().UnixMilli())
	stmt.Step()
	return nil
}

// ---------------------------------------------------------------------------
// Messages
// ---------------------------------------------------------------------------

func (s *Store) SaveMessages(ctx context.Context, sessionID string, msgs []llm.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.db.Exec(`DELETE FROM messages WHERE session_id = '` + escapeSQL(sessionID) + `'`)

	stmt, _, err := s.db.Prepare(
		`INSERT INTO messages(session_id, role, content, tool_calls, created_at) VALUES(?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().UnixMilli()
	for i, msg := range msgs {
		stmt.BindText(1, sessionID)
		stmt.BindText(2, string(msg.Role))
		stmt.BindText(3, msg.Content)
		stmt.BindText(4, marshalToolCalls(msg.ToolCalls))
		stmt.BindInt64(5, now+int64(i))
		if !stmt.Step() {
			return fmt.Errorf("store: insert message %d: %w", i, stmt.Err())
		}
		stmt.Reset()
	}
	return nil
}

func (s *Store) GetMessages(ctx context.Context, sessionID string, limit int) ([]llm.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if limit <= 0 {
		limit = 40
	}
	stmt, _, err := s.db.Prepare(
		`SELECT role, content, tool_calls FROM messages WHERE session_id = ? ORDER BY id ASC LIMIT ?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	stmt.BindText(1, sessionID)
	stmt.BindInt64(2, int64(limit))

	var msgs []llm.Message
	for stmt.Step() {
		msgs = append(msgs, llm.Message{
			Role:      llm.Role(stmt.ColumnText(0)),
			Content:   stmt.ColumnText(1),
			ToolCalls: unmarshalToolCalls(stmt.ColumnText(2)),
		})
	}
	return msgs, nil
}

// GetRecentTurns returns messages from the last N user turns.
func (s *Store) GetRecentTurns(ctx context.Context, sessionID string, turns int) ([]llm.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if turns <= 0 {
		turns = 5
	}
	stmt, _, err := s.db.Prepare(
		`SELECT id FROM messages WHERE session_id = ? AND role = 'user' ORDER BY id DESC LIMIT ?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	stmt.BindText(1, sessionID)
	stmt.BindInt64(2, int64(turns))

	var lastUserID int64 = -1
	for stmt.Step() {
		lastUserID = stmt.ColumnInt64(0)
	}
	if lastUserID < 0 {
		return nil, nil
	}

	stmt2, _, err := s.db.Prepare(
		`SELECT role, content, tool_calls FROM messages WHERE session_id = ? AND id >= ? ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer stmt2.Close()
	stmt2.BindText(1, sessionID)
	stmt2.BindInt64(2, lastUserID)

	var msgs []llm.Message
	for stmt2.Step() {
		msgs = append(msgs, llm.Message{
			Role:      llm.Role(stmt2.ColumnText(0)),
			Content:   stmt2.ColumnText(1),
			ToolCalls: unmarshalToolCalls(stmt2.ColumnText(2)),
		})
	}
	return msgs, nil
}

// SessionExists checks whether a session has been persisted.
func (s *Store) SessionExists(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	stmt, _, err := s.db.Prepare(`SELECT 1 FROM sessions WHERE id = ? LIMIT 1`)
	if err != nil {
		return false
	}
	defer stmt.Close()
	stmt.BindText(1, sessionID)
	return stmt.Step()
}

// FormatConversation builds a readable transcript for nudge review.
func (s *Store) FormatConversation(ctx context.Context, sessionID string, turns int) string {
	msgs, err := s.GetRecentTurns(ctx, sessionID, turns)
	if err != nil || len(msgs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, msg := range msgs {
		switch msg.Role {
		case llm.RoleUser:
			b.WriteString("User: ")
		case llm.RoleAssistant:
			b.WriteString("Agent: ")
		default:
			continue
		}
		c := msg.Content
		if len(c) > 500 {
			c = c[:500] + "..."
		}
		b.WriteString(c + "\n")
		for _, tc := range msg.ToolCalls {
			fmt.Fprintf(&b, "  [tool: %s]\n", tc.Name)
		}
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type storedToolCall struct {
	ID        string         `json:"i"`
	Name      string         `json:"n"`
	Arguments map[string]any `json:"a"`
}

func marshalToolCalls(tcs []llm.ToolCall) string {
	if len(tcs) == 0 {
		return "[]"
	}
	arr := make([]storedToolCall, len(tcs))
	for i, tc := range tcs {
		arr[i] = storedToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments}
	}
	b, _ := json.Marshal(arr)
	return string(b)
}

func unmarshalToolCalls(raw string) []llm.ToolCall {
	if raw == "" || raw == "[]" {
		return nil
	}
	var arr []storedToolCall
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return nil
	}
	result := make([]llm.ToolCall, len(arr))
	for i, tc := range arr {
		result[i] = llm.ToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments}
	}
	return result
}

func escapeSQL(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}
