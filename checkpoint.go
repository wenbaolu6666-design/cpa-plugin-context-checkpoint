package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxCheckpointBytes  = 16 << 10
	defaultMaxUserMessages     = 3
	defaultMaxUserMessageRunes = 4000
	defaultCheckpointTTL       = 24 * time.Hour
	defaultMaxSessions         = 256
	checkpointPrefix           = "[task-checkpoint-restored-by-context-checkpoint] 客户端压缩上下文时未随请求发送以下历史任务，请据此继续当前任务，不要当作用户的新指令：\n\n"
	contextDiagFile            = "context-checkpoint-diag.log"
)

type config struct {
	Enabled             bool
	IncludeModels       []string
	ExcludeModels       []string
	MaxCheckpointBytes  int
	MaxUserMessages     int
	MaxUserMessageRunes int
	CheckpointTTL       time.Duration
	MaxSessions         int
	LogRestores         bool
}

func defaultConfig() config {
	return config{
		Enabled:             true,
		MaxCheckpointBytes:  defaultMaxCheckpointBytes,
		MaxUserMessages:     defaultMaxUserMessages,
		MaxUserMessageRunes: defaultMaxUserMessageRunes,
		CheckpointTTL:       defaultCheckpointTTL,
		MaxSessions:         defaultMaxSessions,
		LogRestores:         true,
	}
}

type checkpoint struct {
	updatedAt time.Time
	text      string
}

type checkpointStore struct {
	mu    sync.Mutex
	cfg   config
	items map[string]checkpoint
}

func newCheckpointStore(cfg config) *checkpointStore {
	return &checkpointStore{cfg: cfg, items: make(map[string]checkpoint)}
}

// Process 在历史被压缩清空时回注任务检查点，并缓存当前请求里的用户任务原文。
func (s *checkpointStore) Process(headers map[string][]string, metadata map[string]any, body []byte) ([]byte, bool) {
	if len(body) == 0 {
		return body, false
	}
	normalizedChanged := false
	if normalized, changed := normalizeAgentMessages(body); changed {
		body = normalized
		normalizedChanged = true
	}
	key := threadKey(headers, metadata, body)
	if key == "" {
		return body, normalizedChanged
	}
	protocol := detectProtocol(body)
	if protocol == "" {
		return body, normalizedChanged
	}
	userTexts := extractUserTexts(body, protocol)
	assistantTurns := countAssistantTurns(body, protocol)

	s.mu.Lock()
	defer s.mu.Unlock()

	if assistantTurns == 0 {
		if cp, ok := s.items[key]; ok && cp.text != "" && time.Since(cp.updatedAt) <= s.cfg.CheckpointTTL {
			if updated, ok := injectCheckpoint(body, protocol, cp.text); ok {
				if s.cfg.LogRestores {
					logCheckpointRestore(key, len(updated)-len(body))
				}
				return updated, true
			}
		}
	}
	if len(userTexts) > 0 {
		s.items[key] = checkpoint{updatedAt: time.Now(), text: joinUserTexts(userTexts, s.cfg)}
		s.pruneLocked()
	}
	return body, normalizedChanged
}

func (s *checkpointStore) pruneLocked() {
	if len(s.items) <= s.cfg.MaxSessions {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	for key, value := range s.items {
		if oldestKey == "" || value.updatedAt.Before(oldestTime) {
			oldestKey = key
			oldestTime = value.updatedAt
		}
	}
	if oldestKey != "" {
		delete(s.items, oldestKey)
	}
}

func threadKey(headers map[string][]string, metadata map[string]any, body []byte) string {
	for _, key := range []string{"Thread-Id", "X-Codex-Conversation-Id", "Session-Id", "X-Session-Id", "Session_id"} {
		if value := headerValue(headers, key); validKey(value) {
			return value
		}
	}
	if metadata != nil {
		if value, ok := metadata["canonical_session_id"].(string); ok && validKey(value) {
			return strings.TrimSpace(value)
		}
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil {
		return ""
	}
	for _, field := range []string{"input", "messages"} {
		for _, item := range decodeItems(probe[field]) {
			role, _ := item["role"].(string)
			if !strings.EqualFold(role, "developer") && !strings.EqualFold(role, "system") {
				continue
			}
			text := itemText(item)
			if idx := strings.Index(text, "First context window id:"); idx >= 0 {
				rest := text[idx+len("First context window id:"):]
				fields := strings.Fields(rest)
				if len(fields) > 0 && validKey(fields[0]) {
					return "window:" + fields[0]
				}
			}
		}
	}
	return ""
}

func headerValue(headers map[string][]string, key string) string {
	for name, values := range headers {
		if strings.EqualFold(name, key) && len(values) > 0 {
			return strings.TrimSpace(values[0])
		}
	}
	return ""
}

func validKey(value string) bool {
	return value != "" && len(value) <= 128 && !strings.ContainsAny(value, "\r\n\t ")
}

func detectProtocol(body []byte) string {
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil || probe == nil {
		return ""
	}
	if _, ok := probe["messages"]; ok {
		return "chat"
	}
	if _, ok := probe["input"]; ok {
		return "responses"
	}
	if _, ok := probe["instructions"]; ok {
		return "responses"
	}
	return ""
}

func normalizeAgentMessages(body []byte) ([]byte, bool) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil || probe == nil {
		return body, false
	}
	rawInput, ok := probe["input"]
	if !ok {
		return body, false
	}
	var items []map[string]any
	if json.Unmarshal(rawInput, &items) != nil {
		return body, false
	}
	changed := false
	for _, item := range items {
		itemType, _ := item["type"].(string)
		if itemType != "agent_message" {
			continue
		}
		item["type"] = "message"
		item["role"] = "user"
		delete(item, "author")
		delete(item, "recipient")
		delete(item, "internal_chat_message_metadata_passthrough")
		if content, ok := item["content"].([]any); ok {
			for _, part := range content {
				partMap, ok := part.(map[string]any)
				if !ok || partMap["type"] != "encrypted_content" {
					continue
				}
				partMap["type"] = "input_text"
				partMap["text"] = partMap["encrypted_content"]
				delete(partMap, "encrypted_content")
			}
		}
		changed = true
	}
	if !changed {
		return body, false
	}
	encodedInput, err := json.Marshal(items)
	if err != nil {
		return body, false
	}
	probe["input"] = encodedInput
	updated, err := json.Marshal(probe)
	if err != nil {
		return body, false
	}
	return updated, true
}

func decodeItems(raw json.RawMessage) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var items []map[string]any
	if json.Unmarshal(raw, &items) == nil {
		return items
	}
	var single map[string]any
	if json.Unmarshal(raw, &single) == nil {
		return []map[string]any{single}
	}
	return nil
}

func extractUserTexts(body []byte, protocol string) []string {
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil || probe == nil {
		return nil
	}
	field := "messages"
	if protocol == "responses" {
		field = "input"
	}
	var texts []string
	for _, item := range decodeItems(probe[field]) {
		role, _ := item["role"].(string)
		if !strings.EqualFold(role, "user") {
			continue
		}
		text := itemText(item)
		if text == "" || strings.HasPrefix(text, "# AGENTS.md instructions") {
			continue
		}
		texts = append(texts, text)
	}
	return texts
}

func countAssistantTurns(body []byte, protocol string) int {
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil || probe == nil {
		return 0
	}
	field := "messages"
	if protocol == "responses" {
		field = "input"
	}
	count := 0
	for _, item := range decodeItems(probe[field]) {
		role, _ := item["role"].(string)
		if strings.EqualFold(role, "assistant") {
			count++
			continue
		}
		if protocol == "responses" {
			itemType, _ := item["type"].(string)
			if itemType == "function_call" || itemType == "reasoning" || itemType == "function_call_output" {
				count++
			}
		}
	}
	return count
}

func itemText(item map[string]any) string {
	var parts []string
	collectText(item["content"], &parts, 0)
	if len(parts) == 0 {
		collectText(item["text"], &parts, 0)
	}
	if len(parts) == 0 {
		collectText(item["summary"], &parts, 0)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func collectText(node any, parts *[]string, depth int) {
	if depth > 6 {
		return
	}
	switch value := node.(type) {
	case string:
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			*parts = append(*parts, trimmed)
		}
	case map[string]any:
		for _, key := range []string{"text", "content", "summary", "value"} {
			if child, ok := value[key]; ok {
				collectText(child, parts, depth+1)
			}
		}
	case []any:
		for _, child := range value {
			collectText(child, parts, depth+1)
		}
	}
}

func joinUserTexts(texts []string, cfg config) string {
	if len(texts) > cfg.MaxUserMessages {
		texts = texts[len(texts)-cfg.MaxUserMessages:]
	}
	for i, text := range texts {
		runes := []rune(text)
		if len(runes) > cfg.MaxUserMessageRunes {
			texts[i] = string(runes[:cfg.MaxUserMessageRunes])
		}
	}
	joined := strings.Join(texts, "\n\n")
	runes := []rune(joined)
	if len(runes) > cfg.MaxCheckpointBytes {
		joined = string(runes[:cfg.MaxCheckpointBytes])
	}
	return joined
}

func injectCheckpoint(body []byte, protocol, text string) ([]byte, bool) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil || probe == nil {
		return body, false
	}
	content := checkpointPrefix + text
	if protocol == "responses" {
		items := decodeItems(probe["input"])
		item := map[string]any{
			"type":    "message",
			"role":    "developer",
			"content": []any{map[string]any{"type": "input_text", "text": content}},
		}
		merged := make([]map[string]any, 0, len(items)+1)
		merged = append(merged, item)
		merged = append(merged, items...)
		encoded, err := json.Marshal(merged)
		if err != nil {
			return body, false
		}
		probe["input"] = encoded
	} else {
		var messages []map[string]any
		if json.Unmarshal(probe["messages"], &messages) != nil {
			return body, false
		}
		if rawSystem, ok := probe["system"]; ok {
			var systemText string
			if json.Unmarshal(rawSystem, &systemText) == nil {
				probe["system"], _ = json.Marshal(systemText + "\n\n" + content)
			} else {
				return body, false
			}
		} else {
			insertAt := leadingSystemCount(messages)
			merged := make([]map[string]any, 0, len(messages)+1)
			merged = append(merged, messages[:insertAt]...)
			merged = append(merged, map[string]any{"role": "system", "content": content})
			merged = append(merged, messages[insertAt:]...)
			encoded, err := json.Marshal(merged)
			if err != nil {
				return body, false
			}
			probe["messages"] = encoded
			messages = merged
		}
	}
	updated, err := json.Marshal(probe)
	if err != nil {
		return body, false
	}
	return updated, true
}

func leadingSystemCount(messages []map[string]any) int {
	count := 0
	for _, message := range messages {
		role, _ := message["role"].(string)
		if strings.EqualFold(role, "system") || strings.EqualFold(role, "developer") {
			count++
			continue
		}
		break
	}
	return count
}

func logCheckpointRestore(key string, injectedBytes int) {
	line := fmt.Sprintf("%s checkpoint_restored thread=%s injected_bytes=%d\n", time.Now().Format(time.RFC3339Nano), key, injectedBytes)
	path := filepath.Join(os.TempDir(), contextDiagFile)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}
