package main

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	schemaVersion     = 8
	pluginVersion     = "0.1.4"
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
	EnumValues  []string
	Description string
}

type metadata struct {
	Name             string
	Version          string
	Author           string
	GitHubRepository string
	License          string
	Logo             string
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
	return okEnvelope(registration(p.detectModels()))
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

func registration(models []string) registrationResult {
	return registrationResult{
		SchemaVersion: schemaVersion,
		Metadata: metadata{
			Name:             "Context Checkpoint",
			Version:          pluginVersion,
			Author:           "wenbaolu6666-design",
			GitHubRepository: "https://github.com/wenbaolu6666-design/cpa-plugin-context-checkpoint",
			License:          "MIT",
			Logo:             "https://raw.githubusercontent.com/wenbaolu6666-design/cpa-plugin-context-checkpoint/main/assets/logo.svg",
			ConfigFields: []configField{
				{
					Name: "enabled", Type: "boolean", Default: "true",
					Description: "是否启用任务检查点回注。开启后，当 Codex 压缩上下文导致请求里没有任何 assistant 历史时，插件会把同一线程最近一次用户任务重新放进请求；关闭后插件仍会拦截但直接放行。默认开启。",
				},
				{
					Name: "include_models", Type: "array", Default: "[]", EnumValues: models,
					Description: "从多选下拉中勾选要启用的模型；选项由网关切注册模型自动生成。留空表示全部模型，也可输入 *。建议只对确实出现压缩丢任务的模型启用。",
				},
				{
					Name: "exclude_models", Type: "array", Default: "[]", EnumValues: models,
					Description: "从多选下拉中勾选要排除的模型；留空表示不排除。用于避免与插件自带检查点逻辑重复注入；step-plan v0.1.21 起已移除自带逻辑，一般无需排除。",
				},
				{
					Name: "max_checkpoint_bytes", Type: "integer", Default: "16384",
					Description: "单个线程检查点的最大字符数。调大可保留更长任务描述，但会增加每次回注的 token；建议 8192–32768，默认 16384。",
				},
				{
					Name: "max_user_messages", Type: "integer", Default: "3",
					Description: "每个线程保留最近几条用户消息。调大可保留更多任务演变，但可能带入过时指令；建议 1–5，默认 3。",
				},
				{
					Name: "max_user_message_runes", Type: "integer", Default: "4000",
					Description: "每条用户消息只保留开头多少个字符。任务指令通常在开头、填充正文在尾部；调大更完整但更费 token，建议 2000–8000，默认 4000。",
				},
				{
					Name: "checkpoint_ttl_hours", Type: "integer", Default: "24",
					Description: "检查点有效小时数。超过后不再回注，避免把很久以前的任务带进新会话；建议 12–48，默认 24。",
				},
				{
					Name: "max_sessions", Type: "integer", Default: "256",
					Description: "最多缓存多少个线程。超出后淘汰最久未更新的线程；内存敏感时调小，建议 64–512，默认 256。",
				},
				{
					Name: "log_restores", Type: "boolean", Default: "true",
					Description: "是否在每次真实回注时写一行诊断到临时目录 context-checkpoint-diag.log。排查时开启，稳定后可关闭；正常请求不写盘。",
				},
			},
		},
		Capabilities: capabilities{RequestIntercept: true},
	}
}

type hostAuthModelsResponse struct {
	Credentials []struct {
		Models []string `json:"models"`
	} `json:"credentials"`
}

// detectModels 通过宿主回调读取当前已注册模型，供配置弹窗生成下拉选项。
func (p *plugin) detectModels() []string {
	raw, err := callHost("host.auth.models", []byte("{}"))
	if err != nil || len(raw) == 0 {
		return []string{"*"}
	}
	body := raw
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(raw, &envelope) == nil && len(envelope.Result) > 0 {
		body = envelope.Result
	}
	var response hostAuthModelsResponse
	if json.Unmarshal(body, &response) != nil {
		return []string{"*"}
	}
	unique := map[string]struct{}{}
	for _, credential := range response.Credentials {
		for _, model := range credential.Models {
			if model = strings.TrimSpace(model); model != "" {
				unique[model] = struct{}{}
			}
		}
	}
	models := make([]string, 0, len(unique)+1)
	models = append(models, "*")
	for model := range unique {
		models = append(models, model)
	}
	sort.Strings(models[1:])
	return models
}

func parseConfig(raw []byte) config {
	cfg := defaultConfig()
	if len(bytes.TrimSpace(raw)) == 0 {
		return cfg
	}
	var values map[string]any
	if yaml.Unmarshal(raw, &values) != nil || values == nil {
		return cfg
	}
	if value, ok := values["enabled"].(bool); ok {
		cfg.Enabled = value
	} else if value, ok := values["enabled"].(string); ok {
		cfg.Enabled = parseBool(value, true)
	}
	cfg.IncludeModels = toStringSlice(values["include_models"])
	cfg.ExcludeModels = toStringSlice(values["exclude_models"])
	if value, ok := values["max_checkpoint_bytes"]; ok {
		cfg.MaxCheckpointBytes = toInt(value, cfg.MaxCheckpointBytes)
	}
	if value, ok := values["max_user_messages"]; ok {
		cfg.MaxUserMessages = toInt(value, cfg.MaxUserMessages)
	}
	if value, ok := values["max_user_message_runes"]; ok {
		cfg.MaxUserMessageRunes = toInt(value, cfg.MaxUserMessageRunes)
	}
	if value, ok := values["checkpoint_ttl_hours"]; ok {
		cfg.CheckpointTTL = timeDurationHours(toInt(value, 24))
	}
	if value, ok := values["max_sessions"]; ok {
		cfg.MaxSessions = toInt(value, cfg.MaxSessions)
	}
	if value, ok := values["log_restores"].(bool); ok {
		cfg.LogRestores = value
	} else if value, ok := values["log_restores"].(string); ok {
		cfg.LogRestores = parseBool(value, true)
	}
	return cfg
}

func toInt(value any, fallback int) int {
	switch number := value.(type) {
	case int:
		if number > 0 {
			return number
		}
	case int64:
		if number > 0 {
			return int(number)
		}
	case float64:
		if number > 0 {
			return int(number)
		}
	case string:
		return parseInt(number, fallback)
	}
	return fallback
}

func toStringSlice(value any) []string {
	switch list := value.(type) {
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if text, ok := item.(string); ok {
				if text = strings.TrimSpace(text); text != "" {
					out = append(out, text)
				}
			}
		}
		return out
	case []string:
		return list
	case string:
		return splitList(list)
	}
	return nil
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
