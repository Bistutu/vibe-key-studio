package targets

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HookTargetStatus 描述单个受支持 AI 工具的 Hook 安装与配置状态。
type HookTargetStatus struct {
	TargetID    string `json:"targetId"`
	Name        string `json:"name"`
	ConfigPath  string `json:"configPath"`
	Installed   bool   `json:"installed"`
	ConfigFound bool   `json:"configFound"`
	HookURL     string `json:"hookUrl"`
	Method      string `json:"method"` // "http" | "command"
	Notes       string `json:"notes,omitempty"`
}

// HookInstaller 负责安全检查、幂等安装与无损卸载各 AI 工具配置文件中的 Keymote Hooks（兼容旧版 Vibe Key 钩子）。
type HookInstaller struct {
	mu      sync.Mutex
	homeDir string
	baseURL func() string
}

var backupSeq atomic.Uint64

// NewHookInstaller 创建绑定主目录与回调地址提供器的 HookInstaller 实例。
func NewHookInstaller(homeDir string, baseURL func() string) (*HookInstaller, error) {
	// Step 1: 缺省主目录时自动解析当前用户 Home 目录。
	if strings.TrimSpace(homeDir) == "" {
		var err error
		homeDir, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home dir: %w", err)
		}
	}
	// Step 2: 补全默认回调地址提供器并返回实例。
	if baseURL == nil {
		baseURL = func() string { return "http://127.0.0.1:17865" }
	}
	return &HookInstaller{homeDir: homeDir, baseURL: baseURL}, nil
}

type hookSpecDef struct {
	TargetID string
	Name     string
	RelPath  string
	Method   string // "http" | "command"
	Notes    string
}

// specs 返回所有支持一键安装 Hooks 的内置 AI 工具定义清单。
func (hi *HookInstaller) specs() []hookSpecDef {
	// Step 1: 返回 Antigravity、Codex、Claude Code 与 Cursor 的 Hook 路径与说明。
	return []hookSpecDef{
		{
			TargetID: "antigravity",
			Name:     "Antigravity",
			RelPath:  filepath.Join(".gemini", "config", "hooks.json"),
			Method:   "command",
			Notes:    "全局 Hooks（fail-open，2s 超时），实时上报 running / waiting_approval / done / error",
		},
		{
			TargetID: "codex",
			Name:     "Codex",
			RelPath:  filepath.Join(".codex", "hooks.json"),
			Method:   "command",
			Notes:    "Codex Hooks（首次需在 Codex 中执行 /hooks 信任）",
		},
		{
			TargetID: "claude-code",
			Name:     "Claude Code / Desktop Code Tab",
			RelPath:  filepath.Join(".claude", "settings.json"),
			Method:   "http",
			Notes:    "原生异步 HTTP Hooks（零子进程开销，同时覆盖 Claude Code CLI 与 Claude Desktop Code Tab）",
		},
		{
			TargetID: "cursor",
			Name:     "Cursor",
			RelPath:  filepath.Join(".cursor", "hooks.json"),
			Method:   "command",
			Notes:    "Cursor Agent Lifecycle Hooks（beforeSubmitPrompt / preToolUse / afterAgentResponse / stop）",
		},
	}
}

// findSpec 按 targetID 查找对应的 Hook 规格定义。
func (hi *HookInstaller) findSpec(targetID string) (hookSpecDef, bool) {
	for _, s := range hi.specs() {
		if s.TargetID == targetID {
			return s, true
		}
	}
	return hookSpecDef{}, false
}

// CheckHooks 检查所有支持目标的 Hook 安装状态，精确核对当前监听 URL 与端口。
func (hi *HookInstaller) CheckHooks() []HookTargetStatus {
	// Step 1: 加锁遍历所有支持目标并读取其现有 JSON 配置。
	hi.mu.Lock()
	defer hi.mu.Unlock()
	base := strings.TrimRight(hi.baseURL(), "/")
	specs := hi.specs()
	out := make([]HookTargetStatus, 0, len(specs))
	// Step 2: 校验 hooks 对象内是否存在精确匹配的当前 hookURL。
	for _, s := range specs {
		cfgPath := filepath.Join(hi.homeDir, s.RelPath)
		hookURL := fmt.Sprintf("%s/v1/hook/%s", base, s.TargetID)
		st := HookTargetStatus{
			TargetID:   s.TargetID,
			Name:       s.Name,
			ConfigPath: cfgPath,
			HookURL:    hookURL,
			Method:     s.Method,
			Notes:      s.Notes,
		}
		root, _, existed, err := readJSONObjectOrEmpty(cfgPath)
		st.ConfigFound = existed
		if existed && err == nil {
			if hooksVal, ok := root["hooks"]; ok {
				st.Installed = entryContainsMarker(hooksVal, hookURL)
			}
		}
		out = append(out, st)
	}
	return out
}

// InstallHook 幂等地将 Keymote 状态钩子合并写入目标配置文件（自动升级去重旧版钩子），保留符号链接、权限并创建 .bak 备份。
func (hi *HookInstaller) InstallHook(targetID string) (HookTargetStatus, error) {
	// Step 1: 查找规格并解析真实写入路径、权限及现有 JSON 对象。
	hi.mu.Lock()
	defer hi.mu.Unlock()
	spec, ok := hi.findSpec(targetID)
	if !ok {
		return HookTargetStatus{}, fmt.Errorf("hook installer does not support target %q", targetID)
	}
	cfgPath := filepath.Join(hi.homeDir, spec.RelPath)
	hookURL := fmt.Sprintf("%s/v1/hook/%s", strings.TrimRight(hi.baseURL(), "/"), spec.TargetID)
	marker := keymoteHookMarker + spec.TargetID
	writePath, perm, root, rawBytes, existed, err := prepareHookConfigFile(cfgPath, "install")
	if err != nil {
		return HookTargetStatus{}, err
	}
	// Step 2: 对已存在非空文件先生成唯一时间戳备份。
	if existed && len(rawBytes) > 0 {
		if err := createBackupFromBytes(writePath, rawBytes); err != nil {
			return HookTargetStatus{}, fmt.Errorf("backup %s: %w", cfgPath, err)
		}
	}
	// Step 3: 按目标工具规范合并钩子项并原子落盘。
	applyTargetHookMerge(targetID, root, hookURL, marker)
	if err := writeJSONObjectAtomic(writePath, root, perm); err != nil {
		return HookTargetStatus{}, err
	}
	return HookTargetStatus{
		TargetID:    spec.TargetID,
		Name:        spec.Name,
		ConfigPath:  cfgPath,
		Installed:   true,
		ConfigFound: true,
		HookURL:     hookURL,
		Method:      spec.Method,
		Notes:       spec.Notes,
	}, nil
}

// prepareHookConfigFile 解析符号链接、读取 JSON 并校验 hooks 字段为对象类型。
func prepareHookConfigFile(cfgPath, op string) (string, os.FileMode, map[string]any, []byte, bool, error) {
	// Step 1: 解析符号链接目标并读取现有 JSON 对象。
	writePath, perm, err := resolveSymlinkTarget(cfgPath)
	if err != nil {
		return "", 0, nil, nil, false, fmt.Errorf("resolve %s: %w", cfgPath, err)
	}
	root, rawBytes, existed, err := readJSONObjectOrEmpty(writePath)
	if err != nil {
		return "", 0, nil, nil, false, fmt.Errorf("read existing %s: %w", cfgPath, err)
	}
	// Step 2: 拒绝覆写非对象类型的已有 hooks 字段。
	if existingHooks, present := root["hooks"]; present && existingHooks != nil {
		if _, isMap := existingHooks.(map[string]any); !isMap {
			return "", 0, nil, nil, existed, fmt.Errorf("cannot %s hooks in %s: existing \"hooks\" field is not a JSON object", op, cfgPath)
		}
	}
	return writePath, perm, root, rawBytes, existed, nil
}

// applyTargetHookMerge 按各 AI 工具配置文件结构合并 Keymote 钩子定义。
func applyTargetHookMerge(targetID string, root map[string]any, hookURL, marker string) {
	// Step 1: 按目标 ID 选择 HTTP 或 fail-open curl 命令行钩子模板。
	switch targetID {
	case "claude-code":
		mergeMatcherHooks(root,
			[]string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Notification", "Stop", "SessionEnd"},
			marker,
			map[string]any{
				"matcher": "",
				"hooks":   []any{map[string]any{"type": "http", "url": hookURL, "async": true, "timeout": 2}},
			},
		)
	case "antigravity":
		cmd := buildFailOpenCurlCommand(hookURL)
		mergeMatcherHooks(root,
			[]string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "PostInvocation", "PermissionRequest", "Stop"},
			marker,
			map[string]any{
				"matcher": "*",
				"hooks":   []any{map[string]any{"type": "command", "command": cmd, "timeout": 2}},
			},
		)
	case "codex":
		cmd := buildFailOpenCurlCommand(hookURL)
		mergeMatcherHooks(root,
			[]string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop"},
			marker,
			map[string]any{
				"matcher": "",
				"hooks":   []any{map[string]any{"type": "command", "command": cmd, "timeout": 2}},
			},
		)
	case "cursor":
		if _, ok := root["version"]; !ok {
			root["version"] = 1
		}
		cmd := buildFailOpenCurlCommand(hookURL)
		mergeCursorHooks(root,
			[]string{"beforeSubmitPrompt", "preToolUse", "afterAgentResponse", "stop"},
			marker,
			map[string]any{"command": cmd, "failClosed": false, "timeout": 2},
		)
	}
}

// UninstallHook 仅移除配置文件中的 Keymote（及旧版兼容）钩子项，无损保留共享 matcher 与用户自有钩子。
func (hi *HookInstaller) UninstallHook(targetID string) (HookTargetStatus, error) {
	// Step 1: 校验目标规格并读取现有配置文件。
	hi.mu.Lock()
	defer hi.mu.Unlock()
	spec, ok := hi.findSpec(targetID)
	if !ok {
		return HookTargetStatus{}, fmt.Errorf("hook installer does not support target %q", targetID)
	}
	cfgPath := filepath.Join(hi.homeDir, spec.RelPath)
	hookURL := fmt.Sprintf("%s/v1/hook/%s", strings.TrimRight(hi.baseURL(), "/"), spec.TargetID)
	marker := keymoteHookMarker + spec.TargetID
	writePath, perm, root, rawBytes, existed, err := prepareHookConfigFile(cfgPath, "uninstall")
	if err != nil {
		return HookTargetStatus{}, err
	}
	if !existed {
		return HookTargetStatus{
			TargetID:    spec.TargetID,
			Name:        spec.Name,
			ConfigPath:  cfgPath,
			Installed:   false,
			ConfigFound: false,
			HookURL:     hookURL,
			Method:      spec.Method,
			Notes:       spec.Notes,
		}, nil
	}
	// Step 2: 备份原文件、剔除带有 Keymote 标记的钩子并原子写回。
	if len(rawBytes) > 0 {
		if err := createBackupFromBytes(writePath, rawBytes); err != nil {
			return HookTargetStatus{}, err
		}
	}
	stripMarkedHooks(root, marker)
	if err := writeJSONObjectAtomic(writePath, root, perm); err != nil {
		return HookTargetStatus{}, err
	}
	return HookTargetStatus{
		TargetID:    spec.TargetID,
		Name:        spec.Name,
		ConfigPath:  cfgPath,
		Installed:   false,
		ConfigFound: true,
		HookURL:     hookURL,
		Method:      spec.Method,
		Notes:       spec.Notes,
	}, nil
}

// stripMarkedHooks 遍历 hooks 对象并仅删除命中 marker 的 Keymote 内层或顶层条目。
func stripMarkedHooks(root map[string]any, marker string) {
	// Step 1: 读取 hooks 映射表，不存在时直接返回。
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return
	}
	// Step 2: 逐事件过滤，若外层 matcher 下仍有其他用户钩子则保留外层 matcher。
	for ev, rawList := range hooksMap {
		list, ok := rawList.([]any)
		if !ok {
			continue
		}
		filtered := filterHookEntries(list, marker)
		if len(filtered) == 0 {
			delete(hooksMap, ev)
		} else {
			hooksMap[ev] = filtered
		}
	}
}

// filterHookEntries 从单个事件钩子列表中剔除匹配 marker 的内层与顶层条目。
func filterHookEntries(list []any, marker string) []any {
	// Step 1: 逐项检查并保留无关用户钩子。
	filtered := make([]any, 0, len(list))
	for _, entry := range list {
		if matcherObj, isMap := entry.(map[string]any); isMap {
			if innerHooks, hasInner := matcherObj["hooks"].([]any); hasInner {
				keptInner := make([]any, 0, len(innerHooks))
				for _, ih := range innerHooks {
					if !entryContainsMarker(ih, marker) {
						keptInner = append(keptInner, ih)
					}
				}
				if len(keptInner) > 0 {
					matcherObj["hooks"] = keptInner
					filtered = append(filtered, matcherObj)
				}
				continue
			}
		}
		if !entryContainsMarker(entry, marker) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// buildFailOpenCurlCommand 构造 1 秒超时、永不失败且输出空 JSON 的 curl 回调命令。
func buildFailOpenCurlCommand(hookURL string) string {
	return fmt.Sprintf(`curl -sS --max-time 1 -X POST -H "Content-Type: application/json" --data-binary @- %q >/dev/null 2>&1 || true; printf '{}'`, hookURL)
}

// mergeMatcherHooks 幂等合并 matcher/hooks 双层结构的事件钩子并去重历史 Keymote 条目。
func mergeMatcherHooks(root map[string]any, events []string, marker string, entry map[string]any) {
	// Step 1: 确保 root["hooks"] 为合法对象。
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
		root["hooks"] = hooksMap
	}
	replacementHooks, _ := entry["hooks"].([]any)
	// Step 2: 逐事件执行就地去重替换或追加新条目。
	for _, ev := range events {
		var list []any
		if existing, ok := hooksMap[ev].([]any); ok {
			list = existing
		}
		hooksMap[ev] = dedupeAndMergeMatcherList(list, marker, entry, replacementHooks)
	}
}

// dedupeAndMergeMatcherList 在单个事件的 matcher 列表中原地更新并去重 Keymote 条目。
func dedupeAndMergeMatcherList(list []any, marker string, entry map[string]any, replacementHooks []any) []any {
	// Step 1: 扫描外层 matcher 与内层 hooks，首条替换、重复剔除。
	replaced := false
	deduped := make([]any, 0, len(list)+1)
	for _, item := range list {
		if matcherObj, isMap := item.(map[string]any); isMap {
			if innerHooks, hasInner := matcherObj["hooks"].([]any); hasInner {
				keptInner := make([]any, 0, len(innerHooks))
				for _, ih := range innerHooks {
					if entryContainsMarker(ih, marker) {
						if !replaced && len(replacementHooks) > 0 {
							keptInner = append(keptInner, deepCopyAny(replacementHooks[0]))
							replaced = true
						}
						continue
					}
					keptInner = append(keptInner, ih)
				}
				if len(keptInner) > 0 {
					matcherObj["hooks"] = keptInner
					deduped = append(deduped, matcherObj)
				}
				continue
			}
		}
		if entryContainsMarker(item, marker) {
			if !replaced {
				deduped = append(deduped, deepCopyMap(entry))
				replaced = true
			}
			continue
		}
		deduped = append(deduped, item)
	}
	// Step 2: 若此前未安装过则追加完整新条目。
	if !replaced {
		deduped = append(deduped, deepCopyMap(entry))
	}
	return deduped
}

// mergeCursorHooks 幂等合并 Cursor 扁平数组结构的事件钩子。
func mergeCursorHooks(root map[string]any, events []string, marker string, entry map[string]any) {
	// Step 1: 确保 root["hooks"] 存在。
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
		root["hooks"] = hooksMap
	}
	// Step 2: 逐事件原地替换或追加 Keymote 钩子。
	for _, ev := range events {
		var list []any
		if existing, ok := hooksMap[ev].([]any); ok {
			list = existing
		}
		replaced := false
		for i, item := range list {
			if entryContainsMarker(item, marker) {
				list[i] = deepCopyMap(entry)
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, deepCopyMap(entry))
		}
		hooksMap[ev] = list
	}
}

// entryContainsMarker 通过 JSON 序列化检查任意钩子条目是否包含指定 Keymote 标记。
func entryContainsMarker(entry any, marker string) bool {
	raw, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), marker)
}

// deepCopyMap 保留 json.Number 精度地深拷贝通用 map 对象。
func deepCopyMap(in map[string]any) map[string]any {
	// Step 1: 经 JSON 编码再以 UseNumber 解码，防止大整数退化为浮点。
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return in
	}
	return out
}

// deepCopyAny 保留 json.Number 精度地深拷贝任意 JSON 值。
func deepCopyAny(in any) any {
	// Step 1: 经 JSON 编码再以 UseNumber 解码返回独立副本。
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return in
	}
	return out
}

// resolveSymlinkTarget 解析配置文件的符号链接目标与原有文件权限，避免原子替换破坏软链。
func resolveSymlinkTarget(path string) (string, os.FileMode, error) {
	// Step 1: Lstat 检查文件是否存在及其是否为符号链接。
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path, 0o600, nil
		}
		return "", 0, err
	}
	// Step 2: 符号链接时解析最终目标（兼容悬空软链），普通文件直接返回原路径与权限。
	if info.Mode()&os.ModeSymlink != 0 {
		if resolved, evalErr := filepath.EvalSymlinks(path); evalErr == nil {
			perm := os.FileMode(0o600)
			if targetInfo, statErr := os.Stat(resolved); statErr == nil {
				perm = targetInfo.Mode().Perm()
			}
			return resolved, perm, nil
		}
		linkDest, readErr := os.Readlink(path)
		if readErr != nil {
			return "", 0, readErr
		}
		if !filepath.IsAbs(linkDest) {
			linkDest = filepath.Join(filepath.Dir(path), linkDest)
		}
		return filepath.Clean(linkDest), 0o600, nil
	}
	return path, info.Mode().Perm(), nil
}

// readJSONObjectOrEmpty 读取指定路径的 JSON 对象，不存在或空文件时返回空 map。
func readJSONObjectOrEmpty(path string) (map[string]any, []byte, bool, error) {
	// Step 1: 读取文件字节并区分不存在与空内容。
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil, false, nil
		}
		return nil, nil, false, err
	}
	if len(bytesTrimSpace(data)) == 0 {
		return map[string]any{}, data, true, nil
	}
	// Step 2: 使用 UseNumber 解码 JSON 顶层对象。
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, data, true, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, data, true, nil
}

// createBackupFromBytes 以纳秒时间戳加自增序号写入 0600 备份文件并裁剪超量旧备份。
func createBackupFromBytes(path string, data []byte) error {
	seq := backupSeq.Add(1)
	bakPath := fmt.Sprintf("%s.vibe-key.%s-%04d.bak", path, time.Now().Format("20060102-150405.000000000"), seq%10000)
	if err := os.WriteFile(bakPath, data, 0o600); err != nil {
		return err
	}
	pruneBackups(path, maxHookBackupsKept)
	return nil
}

// pruneBackups 仅保留指定数量的最新 Vibe Key 备份文件，清理更早的历史备份。
func pruneBackups(path string, keep int) {
	// Step 1: 扫描同目录中匹配前缀与后缀的备份文件。
	if keep <= 0 {
		return
	}
	dir := filepath.Dir(path)
	prefix := filepath.Base(path) + ".vibe-key."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var backups []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".bak") {
			backups = append(backups, e.Name())
		}
	}
	// Step 2: 按文件名排序并删除超出保留上限的最旧备份。
	if len(backups) <= keep {
		return
	}
	sort.Strings(backups)
	for _, old := range backups[:len(backups)-keep] {
		_ = os.Remove(filepath.Join(dir, old))
	}
}

// writeJSONObjectAtomic 经临时文件 Chmod+Sync+Rename 原子写入格式化后的 JSON 配置文件。
func writeJSONObjectAtomic(path string, obj map[string]any, perm os.FileMode) error {
	// Step 1: 确保父目录存在并序列化带末尾换行的 JSON 字节。
	if perm == 0 {
		perm = 0o600
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	data = append(data, '\n')
	// Step 2: 写入同目录临时文件、设置权限并同步刷盘后原子重命名。
	tmp, err := os.CreateTemp(dir, ".vibe-key-hook-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
