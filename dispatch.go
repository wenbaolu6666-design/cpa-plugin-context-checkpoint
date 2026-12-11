package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	schemaVersion     = 8
	pluginVersion     = "0.1.0"
	methodRegister    = "plugin.register"
	methodReconfigure = "plugin.reconfigure"
	methodBefore      = "request.intercept_before"
	methodAfter       = "request.intercept_after"
	methodQuiesce     = "plugin.quiesce"
	methodShutdown    = "plugin.shutdown"
)

type capabilities struct {
	RequestIntercept bool `json:"request_interceptor"`
}

type configField struct {
	Name        string
	Type        string
	Default     string
	Description string
}

type metadata struct {
	Name             string
	Version          string
	Author           string
	GitHubRepository string
	License          string
	ConfigFields     []configField
}

type registrationResult struct {
	SchemaVersion uint32 `json:"schema_version"`
	Metadata      metadata
	Capabilities  capabilities
}

type lifecycle struct {
	ConfigYAML    []byte `json:"config_yaml"`
	SchemaVersion uint32 `json:"schema_version"`
}

type interceptRequest struct {
	RequestID      string
	TraceID        string
	Model          string
	RequestedModel string
	SourceFormat   string
	ToFormat       string
	Stream         bool
	Headers        map[string][]string
	Body           []byte
	Metadata       map[string]any
}

type interceptResponse struct {
	Body []byte
}

type envelope struct {
	OK     bool         `json:"ok"`
	Result any          `json:"result,omitempty"`
	Error  *pluginError `json:"error,omitempty"`
}

type pluginError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type plugin struct {
	mu    sync.RWMutex
	cfg   config
	store *checkpointStore
}

func newPlugin() *plugin {
	cfg := defaultConfig()
	return &plugin{cfg: cfg, store: newCheckpointStore(cfg)}
}

func (p *plugin) handle(method string, req []byte) (out []byte) {
	defer func() {
		if recover() != nil {
			out = errorEnvelope("plugin_error", "internal plugin error")
			if method == methodBefore || method == methodAfter {
				out = okEnvelope(struct{}{})
			}
		}
	}()
	switch method {
	case methodRegister, methodReconfigure:
		return p.configure(req)
	case methodBefore:
		return p.intercept(req)
	case methodAfter, methodQuiesce, methodShutdown:
		return okEnvelope(struct{}{})
	}
	return errorEnvelope("unknown_method", "unknown method: "+method)
}

func (p *plugin) configure(raw []byte) []byte {
	var in lifecycle
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorEnvelope("invalid_config", "invalid lifecycle payload")
		}
	}
	cfg := parseConfig(in.ConfigYAML)
	p.mu.Lock()
	p.cfg = cfg
	p.store = newCheckpointStore(cfg)
	p.mu.Unlock()
	return okEnvelope(registration())
}

func (p *plugin) intercept(raw []byte) []byte {
	var in interceptRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return okEnvelope(struct{}{})
	}
	p.mu.RLock()
	cfg := p.cfg
	store := p.store
	p.mu.RUnlock()
	if !cfg.Enabled || store == nil {
		return okEnvelope(struct{}{})
	}
	model := strings.TrimSpace(in.RequestedModel)
	if model == "" {
		model = strings.TrimSpace(in.Model)
	}
	if !cfg.AllowsModel(model) {
		return okEnvelope(struct{}{})
	}
	modified, changed := store.Process(in.Headers, in.Metadata, in.Body)
	if !changed {
		return okEnvelope(struct{}{})
	}
	return okEnvelope(interceptResponse{Body: modified})
}

func registration() registrationResult {
	return registrationResult{
		SchemaVersion: schemaVersion,
		Metadata: metadata{
			Name:             "Context Checkpoint",
			Version:          pluginVersion,
			Author:           "wenbaolu6666-design",
			GitHubRepository: "https://github.com/wenbaolu6666-design/cpa-plugin-context-checkpoint",
			License:          "MIT",
			ConfigFields: []configField{
				{Name: "enabled", Type: "bool", Default: "true", Description: "Enable task checkpoint restoration"},
				{Name: "include_models", Type: "string", Default: "", Description: "Comma-separated model globs to include; empty means all"},
				{Name: "exclude_models", Type: "string", Default: "", Description: "Comma-separated model globs to exclude"},
				{Name: "max_checkpoint_bytes", Type: "int", Default: "16384", Description: "Maximum checkpoint text size"},
				{Name: "max_user_messages", Type: "int", Default: "3", Description: "Maximum user messages kept per thread"},
				{Name: "max_user_message_runes", Type: "int", Default: "4000", Description: "Maximum characters kept from the head of each user message"},
				{Name: "checkpoint_ttl_hours", Type: "int", Default: "24", Description: "Checkpoint time to live in hours"},
				{Name: "max_sessions", Type: "int", Default: "256", Description: "Maximum cached threads"},
				{Name: "log_restores", Type: "bool", Default: "true", Description: "Append one diagnostic line when a checkpoint is restored"},
			},
		},
		Capabilities: capabilities{RequestIntercept: true},
	}
}

func parseConfig(raw []byte) config {
	cfg := defaultConfig()
	kv := parseYAMLStrings(raw)
	if v, ok := kv["enabled"]; ok {
		cfg.Enabled = parseBool(v, true)
	}
	if v, ok := kv["include_models"]; ok {
		cfg.IncludeModels = splitList(v)
	}
	if v, ok := kv["exclude_models"]; ok {
		cfg.ExcludeModels = splitList(v)
	}
	if v, ok := kv["max_checkpoint_bytes"]; ok {
		cfg.MaxCheckpointBytes = parseInt(v, cfg.MaxCheckpointBytes)
	}
	if v, ok := kv["max_user_messages"]; ok {
		cfg.MaxUserMessages = parseInt(v, cfg.MaxUserMessages)
	}
	if v, ok := kv["max_user_message_runes"]; ok {
		cfg.MaxUserMessageRunes = parseInt(v, cfg.MaxUserMessageRunes)
	}
	if v, ok := kv["checkpoint_ttl_hours"]; ok {
		cfg.CheckpointTTL = timeDurationHours(parseInt(v, 24))
	}
	if v, ok := kv["max_sessions"]; ok {
		cfg.MaxSessions = parseInt(v, cfg.MaxSessions)
	}
	if v, ok := kv["log_restores"]; ok {
		cfg.LogRestores = parseBool(v, true)
	}
	return cfg
}

func parseYAMLStrings(raw []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		value = strings.Trim(value, string(rune(34))+string(rune(39)))
		out[key] = value
	}
	return out
}

func parseBool(value string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return fallback
}

func parseInt(value string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func timeDurationHours(hours int) time.Duration {
	return time.Duration(hours) * time.Hour
}

func splitList(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (cfg config) AllowsModel(model string) bool {
	if len(cfg.IncludeModels) > 0 && !matchAny(model, cfg.IncludeModels) {
		return false
	}
	if matchAny(model, cfg.ExcludeModels) {
		return false
	}
	return true
}

func matchAny(model string, patterns []string) bool {
	for _, pattern := range patterns {
		if pattern == "*" || pattern == model {
			return true
		}
		if strings.HasSuffix(pattern, "*") && strings.HasPrefix(model, strings.TrimSuffix(pattern, "*")) {
			return true
		}
	}
	return false
}

func okEnvelope(result any) []byte {
	raw, _ := json.Marshal(envelope{OK: true, Result: result})
	return raw
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(envelope{OK: false, Error: &pluginError{Code: code, Message: message}})
	return raw
}
