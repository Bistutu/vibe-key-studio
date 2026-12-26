package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

var (
	validProfileIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	validAccentColorRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	validURLSchemeRe   = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,31}$`)
)

var blockedURLSchemes = map[string]bool{
	"file": true, "smb": true, "cifs": true, "ssh": true,
	"sftp": true, "ftp": true, "afp": true, "nfs": true,
	"telnet": true, "javascript": true, "vbscript": true, "data": true,
	"applescript": true, "terminal": true, "vnc": true, "rdp": true,
	"x-man-page": true,
}

// NormalizeProfileID 将任意应用名或标识转换为安全的文件名 slug；纯非 ASCII 名称回退为确定性哈希 slug。
func NormalizeProfileID(raw string) string {
	// Step 1: 尝试直接提取 ASCII 安全标识。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if ascii := asciiSlug(trimmed); ascii != "" {
		return ascii
	}

	// Step 2: 非 ASCII 名称回退为基于 SHA-256 前缀的稳定标识。
	sum := sha256.Sum256([]byte(trimmed))
	return fmt.Sprintf("custom-%x", sum[:4])
}

// asciiSlug 从字符串中提取小写字母数字与连字符组成的安全短标识。
func asciiSlug(raw string) string {
	// Step 1: 遍历字符保留合法字符并折叠连续分隔符。
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == ' ' || r == '.' || r == '/':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}

	// Step 2: 去除首尾连字符并限制最大长度 64。
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

// deriveProfileID 根据应用名称或 BundleID 推导不与内置目标冲突的默认配置 ID。
func deriveProfileID(name string, bundleIDs []string) string {
	// Step 1: 优先依据应用名称生成 slug，若命中内置保留名则加 custom- 前缀。
	if slug := asciiSlug(name); slug != "" {
		if IsReservedBuiltinID(slug) {
			return "custom-" + slug
		}
		return slug
	}

	// Step 2: 名称无 ASCII 字符时回退至首个合法 BundleID 或哈希标识。
	for _, bid := range bundleIDs {
		if slug := asciiSlug(bid); slug != "" {
			if IsReservedBuiltinID(slug) {
				return "custom-" + slug
			}
			return slug
		}
	}
	return NormalizeProfileID(name)
}

// ValidateProfile 按本地自定义配置策略校验并规范化 ProfileSpec。
func ValidateProfile(p *ProfileSpec) error {
	return ValidateProfileWithOptions(p, ProfileValidationOptions{
		AllowUnsafeActions: true,
		AllowExternalHTTP:  false,
	})
}

// ValidateProfileWithOptions 按指定安全策略校验并规范化 ProfileSpec。
func ValidateProfileWithOptions(p *ProfileSpec, opts ProfileValidationOptions) error {
	// Step 1: 校验配置标识、保留名限制、颜色格式与窗口标题正则。
	if err := validateProfileIdentity(p); err != nil {
		return err
	}
	// Step 2: 补全 focus 动作并递归校验全部声明式动作与状态轮询配置。
	return validateProfileActionsAndStatus(p, opts)
}

// validateProfileIdentity 校验并回填 ProfileSpec 的名称、ID、版本、图标、主题色及匹配正则。
func validateProfileIdentity(p *ProfileSpec) error {
	// Step 1: 校验名称与 ID 格式，阻断与内置目标保留 ID 的冲突。
	if p == nil {
		return errors.New("profile is nil")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return errors.New("profile name is required")
	}
	p.ID = strings.TrimSpace(strings.ToLower(p.ID))
	if p.ID == "" {
		p.ID = deriveProfileID(p.Name, p.Match.BundleIDs)
	}
	if !validProfileIDRe.MatchString(p.ID) {
		return fmt.Errorf("invalid profile id %q: must match %s", p.ID, validProfileIDRe.String())
	}
	if IsReservedBuiltinID(p.ID) {
		return fmt.Errorf("profile id %q is reserved for a built-in target", p.ID)
	}

	// Step 2: 补齐版本、默认图标、十六进制强调色并验证窗口标题正则表达式。
	if p.Version <= 0 {
		p.Version = CurrentProfileVersion
	}
	if p.Icon == "" {
		p.Icon = "sparkles"
	}
	p.AccentColor = strings.TrimSpace(p.AccentColor)
	if p.AccentColor == "" {
		p.AccentColor = "#6366F1"
	} else if !validAccentColorRe.MatchString(p.AccentColor) {
		return fmt.Errorf("invalid accentColor %q: must be #RGB or #RRGGBB hex", p.AccentColor)
	}
	if strings.TrimSpace(p.Match.WindowTitleRegex) != "" {
		if _, err := regexp.Compile(p.Match.WindowTitleRegex); err != nil {
			return fmt.Errorf("invalid windowTitleRegex %q: %w", p.Match.WindowTitleRegex, err)
		}
	}
	return nil
}

// validateProfileActionsAndStatus 校验 ProfileSpec 动作表、激活延迟及状态采集配置。
func validateProfileActionsAndStatus(p *ProfileSpec, opts ProfileValidationOptions) error {
	// Step 1: 确保存在默认 focus 动作并递归校验全部自定义动作。
	if p.Actions == nil {
		p.Actions = map[string]ActionSpec{}
	}
	if _, hasFocus := p.Actions["focus"]; !hasFocus {
		p.Actions["focus"] = ActionSpec{Type: "activate"}
	}
	for name, spec := range p.Actions {
		if err := validateActionSpec(name, spec, 0, opts); err != nil {
			return err
		}
	}

	// Step 2: 钳制激活延迟并规范化状态来源、Hook 路径及轮询 URL 安全边界。
	if p.Activation.DelayMs < 0 {
		p.Activation.DelayMs = 0
	} else if p.Activation.DelayMs > MaxActionDelayMs {
		p.Activation.DelayMs = MaxActionDelayMs
	}
	if p.Status.Source == "" {
		p.Status.Source = "process"
	}
	if p.Status.HookEndpoint == "" {
		p.Status.HookEndpoint = "/v1/hook/" + p.ID
	}
	if strings.TrimSpace(p.Status.PollURL) != "" {
		if err := validateHTTPURL(p.Status.PollURL, opts.AllowExternalHTTP); err != nil {
			return fmt.Errorf("invalid status.pollUrl: %w", err)
		}
	}
	if p.Status.IdleTimeoutSec <= 0 {
		p.Status.IdleTimeoutSec = 300
	}
	return nil
}

// validateActionSpec 递归校验单个声明式动作的类型、嵌套深度、延迟及安全边界。
func validateActionSpec(name string, spec ActionSpec, depth int, opts ProfileValidationOptions) error {
	// Step 1: 检查嵌套深度与执行延迟范围。
	if depth > MaxSequenceDepth {
		return fmt.Errorf("action %q exceeds max sequence depth (%d)", name, MaxSequenceDepth)
	}
	if spec.DelayMs < 0 || spec.DelayMs > MaxActionDelayMs {
		return fmt.Errorf("action %q delayMs %d out of range [0, %d]", name, spec.DelayMs, MaxActionDelayMs)
	}

	// Step 2: 按动作类型分派字段与安全策略校验。
	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "activate", "dictation", "smart_confirm", "smart_cancel", "scroll":
		return nil
	case "shortcut":
		if len(spec.Keys) == 0 {
			return fmt.Errorf("shortcut action %q has empty keys", name)
		}
		return nil
	case "url":
		if err := validateActionURL(spec.URL); err != nil {
			return fmt.Errorf("url action %q: %w", name, err)
		}
		return nil
	case "http":
		if err := validateHTTPURL(spec.URL, opts.AllowExternalHTTP); err != nil {
			return fmt.Errorf("http action %q: %w", name, err)
		}
		return nil
	case "cli", "applescript":
		return validateUnsafeScriptAction(name, spec, opts)
	case "sequence":
		return validateSequenceAction(name, spec.Steps, depth, opts)
	default:
		return fmt.Errorf("action %q has unsupported type %q", name, spec.Type)
	}
}

// validateUnsafeScriptAction 校验 cli 与 applescript 动作的授权开关及必填内容。
func validateUnsafeScriptAction(name string, spec ActionSpec, opts ProfileValidationOptions) error {
	// Step 1: 确认导入或安全策略允许不安全脚本动作。
	kind := strings.ToLower(strings.TrimSpace(spec.Type))
	if !opts.AllowUnsafeActions {
		return fmt.Errorf("untrusted %s action %q rejected during import (AllowUnsafeActions=false)", kind, name)
	}
	// Step 2: 确认命令或脚本正文非空。
	if kind == "cli" && strings.TrimSpace(spec.Command) == "" {
		return fmt.Errorf("cli action %q has empty command", name)
	}
	if kind == "applescript" && strings.TrimSpace(spec.Script) == "" {
		return fmt.Errorf("applescript action %q has empty script", name)
	}
	return nil
}

// validateSequenceAction 校验复合动作序列步数上限并递归检查每一步。
func validateSequenceAction(name string, steps []ActionSpec, depth int, opts ProfileValidationOptions) error {
	// Step 1: 校验序列非空且不超过最大步数限制。
	if len(steps) == 0 {
		return fmt.Errorf("sequence action %q has no steps", name)
	}
	if len(steps) > MaxSequenceSteps {
		return fmt.Errorf("sequence action %q exceeds max steps (%d > %d)", name, len(steps), MaxSequenceSteps)
	}
	// Step 2: 递归校验子步骤。
	for i, step := range steps {
		if err := validateActionSpec(fmt.Sprintf("%s[%d]", name, i), step, depth+1, opts); err != nil {
			return err
		}
	}
	return nil
}

// validateActionURL 校验 url 类型动作的协议格式并拦截危险协议头。
func validateActionURL(raw string) error {
	// Step 1: 解析 URL 并提取小写协议名。
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))

	// Step 2: 校验协议名语法并拒绝黑名单协议。
	if scheme == "" || !validURLSchemeRe.MatchString(scheme) {
		return fmt.Errorf("invalid url scheme %q", u.Scheme)
	}
	if blockedURLSchemes[scheme] {
		return fmt.Errorf("blocked url scheme %q", scheme)
	}
	return nil
}

// validateHTTPURL 校验 HTTP/HTTPS 地址并在禁止外网时强制限制为本机回环地址。
func validateHTTPURL(raw string, allowExternal bool) error {
	// Step 1: 解析并校验协议头必须为 http 或 https。
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("http url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse http url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("http url must use http or https scheme, got %q", u.Scheme)
	}

	// Step 2: 校验主机名非空并在默认安全模式下阻断非回环主机（防 SSRF）。
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("http url missing host")
	}
	if !allowExternal && !IsLoopbackHost(host) {
		return fmt.Errorf("non-loopback http host %q is not allowed", host)
	}
	return nil
}

// IsLoopbackHost 判断主机名在语法上是否为本机回环地址（localhost、127.0.0.0/8 或 ::1）。
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
