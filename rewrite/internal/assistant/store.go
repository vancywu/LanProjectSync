package assistant

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxConversations     = 100
	maxStoredMessages    = 360
	maxStoredContent     = 96 * 1024
	maxConversationBytes = 16 << 20
)

func randToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func ensureDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return os.Chmod(path, 0700)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := ensureDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".assistant-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		tmp.Close()
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if err = tmp.Chmod(0600); err != nil {
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > limit {
		return nil, fmt.Errorf("文件过大（超过 %d KB）", limit/1024)
	}
	return buf, nil
}

func quarantine(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	_ = os.Rename(path, path+".corrupt-"+fmt.Sprint(time.Now().Unix()))
}

// Store owns the assistant configuration, secret, and per-conversation JSON.
// It deliberately does not use the project's sync cache: assistant history has
// different retention and secrecy requirements.
type Store struct {
	dir string
}

func NewStore(dir string) (*Store, error) {
	dir = filepath.Clean(dir)
	if err := ensureDir(dir); err != nil {
		return nil, err
	}
	if err := ensureDir(filepath.Join(dir, "conversations")); err != nil {
		return nil, err
	}
	if err := ensureDir(filepath.Join(dir, "skills")); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }
func (s *Store) convPath(id string) string {
	return filepath.Join(s.dir, "conversations", id+".json")
}

func (s *Store) LoadConfig() (Config, error) {
	raw, err := readLimited(s.path("config.json"), 256*1024)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return DefaultConfig(), err
	}
	var cfg Config
	if err = json.Unmarshal(raw, &cfg); err != nil {
		quarantine(s.path("config.json"))
		return DefaultConfig(), fmt.Errorf("助手配置损坏，已恢复默认值：%w", err)
	}
	cfg.Normalize()
	return cfg, nil
}

func (s *Store) SaveConfig(cfg Config) error {
	cfg.Normalize()
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.path("config.json"), raw)
}

func (s *Store) LoadKey() (string, error) {
	raw, err := readLimited(s.path("secret.bin"), 128*1024)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := unprotect(raw)
	if err != nil {
		quarantine(s.path("secret.bin"))
		return "", fmt.Errorf("助手密钥无法解密，已忽略：%w", err)
	}
	var secret struct {
		Key string `json:"api_key"`
	}
	if err = json.Unmarshal(plain, &secret); err != nil {
		quarantine(s.path("secret.bin"))
		return "", fmt.Errorf("助手密钥文件损坏，已忽略：%w", err)
	}
	return secret.Key, nil
}

func (s *Store) SaveKey(key string) error {
	key = strings.TrimSpace(key)
	if len(key) > 16*1024 {
		return errors.New("API Key 过长")
	}
	if key == "" {
		err := os.Remove(s.path("secret.bin"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	raw, err := json.Marshal(struct {
		Key string `json:"api_key"`
	}{Key: key})
	if err != nil {
		return err
	}
	protected, err := protect(raw)
	if err != nil {
		return err
	}
	return writeAtomic(s.path("secret.bin"), protected)
}

func (s *Store) LoadConversations() ([]*Conversation, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "conversations"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Conversation
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, readErr := readLimited(filepath.Join(s.dir, "conversations", entry.Name()), maxConversationBytes)
		if readErr != nil {
			continue
		}
		var conv Conversation
		if json.Unmarshal(raw, &conv) != nil || !validID(conv.ID) || conv.ID != strings.TrimSuffix(entry.Name(), ".json") {
			quarantine(filepath.Join(s.dir, "conversations", entry.Name()))
			continue
		}
		normalizeConversation(&conv)
		out = append(out, &conv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	if len(out) > maxConversations {
		for _, old := range out[maxConversations:] {
			_ = os.Remove(s.convPath(old.ID))
		}
		out = out[:maxConversations]
	}
	return out, nil
}

func (s *Store) SaveConversation(conv *Conversation) error {
	if conv == nil || !validID(conv.ID) {
		return errors.New("无效的会话")
	}
	normalizeConversation(conv)
	// Keep a single file bounded even when tool outputs are large. Drop whole
	// user turns so a provider request never starts with an orphaned tool
	// result; the summary is invalidated if it covered the dropped messages.
	// The first pass uses a cheap byte estimate to avoid re-marshaling tens of
	// megabytes once per dropped turn; the second pass is the exact guard.
	for storedConversationBytes(conv) > maxConversationBytes {
		if !dropOldestTurn(conv) {
			break
		}
	}
	raw, err := json.Marshal(conv)
	if err != nil {
		return err
	}
	for len(raw) > maxConversationBytes {
		if !dropOldestTurn(conv) {
			break
		}
		raw, err = json.Marshal(conv)
		if err != nil {
			return err
		}
	}
	return writeAtomic(s.convPath(conv.ID), raw)
}

func storedConversationBytes(conv *Conversation) int {
	total := 512 + len(conv.Title) + len(conv.Summary)
	for _, message := range conv.Messages {
		total += 256 + len(message.ID) + len(message.Content) + len(message.Reasoning) + len(message.ToolCallID) + len(message.Name)
		for _, call := range message.ToolCalls {
			total += 128 + len(call.ID) + len(call.Name) + len(call.Arguments)
		}
	}
	return total
}

func dropOldestTurn(conv *Conversation) bool {
	if len(conv.Messages) == 0 {
		return false
	}
	start := 0
	for start < len(conv.Messages) && conv.Messages[start].Role != RoleUser {
		start++
	}
	if start >= len(conv.Messages) {
		return false
	}
	end := start + 1
	for end < len(conv.Messages) && conv.Messages[end].Role != RoleUser {
		end++
	}
	dropped := end
	conv.Messages = append([]Message(nil), conv.Messages[end:]...)
	if conv.SummaryThrough > dropped {
		conv.SummaryThrough -= dropped
	} else {
		conv.SummaryThrough = 0
		conv.Summary = ""
	}
	return true
}

func (s *Store) DeleteConversation(id string) error {
	if !validID(id) {
		return errors.New("无效的会话")
	}
	_ = os.RemoveAll(filepath.Join(s.dir, "outbox", id))
	err := os.Remove(s.convPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func validID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func normalizeConversation(conv *Conversation) {
	if conv.Created == 0 {
		conv.Created = now()
	}
	if conv.Updated == 0 {
		conv.Updated = conv.Created
	}
	if conv.Title == "" {
		conv.Title = "新对话"
	}
	if r := []rune(conv.Title); len(r) > 120 {
		conv.Title = string(r[:120]) + "…"
	}
	if conv.SummaryThrough < 0 {
		conv.SummaryThrough = 0
	}
	for i := range conv.Messages {
		msg := &conv.Messages[i]
		if msg.ID == "" {
			msg.ID = newID("m")
		}
		if msg.Created == 0 {
			msg.Created = conv.Updated
		}
		msg.Content = capStoredText(msg.Content, maxStoredContent)
		msg.Reasoning = capStoredText(msg.Reasoning, 24*1024)
		for j := range msg.ToolCalls {
			msg.ToolCalls[j].Arguments = capStoredText(msg.ToolCalls[j].Arguments, 16*1024)
		}
	}
	if len(conv.Messages) > maxStoredMessages {
		drop := len(conv.Messages) - maxStoredMessages
		conv.Messages = append([]Message(nil), conv.Messages[drop:]...)
		// Never start a stored transcript with a tool result: the matching
		// assistant tool-call may have been dropped, and providers reject an
		// orphaned tool message.
		start := 0
		for start < len(conv.Messages) && conv.Messages[start].Role != RoleUser {
			start++
		}
		if start > 0 {
			drop += start
			conv.Messages = append([]Message(nil), conv.Messages[start:]...)
		}
		if conv.SummaryThrough > drop {
			conv.SummaryThrough -= drop
		} else {
			conv.SummaryThrough = 0
			conv.Summary = ""
		}
	}
}

func capStoredText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	r := []rune(text)
	used := 0
	end := 0
	for end < len(r) {
		size := utf8.RuneLen(r[end])
		if size < 0 {
			size = 1
		}
		if used+size > limit {
			break
		}
		used += size
		end++
	}
	return string(r[:end]) + "\n…（内容过长，已截断）"
}
