package chat

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"

	"slimebot/internal/constants"
	"slimebot/internal/tools"
)

type toolRiskTier int

const (
	toolRiskSafe toolRiskTier = iota
	toolRiskReview
	toolRiskHardline
)

type commandRiskRule struct {
	pattern     *regexp.Regexp
	description string
}

// Hardline patterns identify catastrophic host-level operations that auto_review
// must never approve automatically (inspired by hermes-agent HARDLINE_PATTERNS).
var hardlineCommandRules = []commandRiskRule{
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?rm(?:\.exe)?\s+(?:-\S+\s+)*["']?(?:/(?:\.\.?/)*\*?|(?:~|\$\{?HOME\}?)(?:/\*?)?|[a-z]:[\\/]\*?)(?:["']?(?:\s|$|[;|&)]))`), "recursive delete of root, drive root, or home directory"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?rm(?:\.exe)?\s+(?:-\S+\s+)*["']?/(?:etc|usr|var|bin|sbin|boot|lib|home|root)(?:/\*?)?["']?(?:\s|$|[;|&)])`), "recursive delete of system directory"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:remove-item|ri|del|erase|rd|rmdir)\b[^\n;|&]*\s(?:-r(?:ec(?:urse)?)?|/s)\b[^\n;|&]*["']?(?:[a-z]:[\\/]\*?|\\(?:\s|$))`), "Windows recursive delete of drive root"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?mkfs(?:\.[a-z0-9]+)?\b`), "format filesystem (mkfs)"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?dd\b[^\n]*\bof=/dev/(?:sd|nvme|hd|mmcblk|vd|xvd)[a-z0-9]*`), "dd write to raw block device"},
	{regexp.MustCompile(`(?i)>\s*/dev/(?:sd|nvme|hd|mmcblk|vd|xvd)[a-z0-9]*\b`), "redirect write to raw block device"},
	{regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;\s*:`), "fork bomb"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?kill\s+(?:-\S+\s+)*-1\b`), "kill all processes"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?(?:shutdown|reboot|halt|poweroff)(?:\.exe)?\b`), "system shutdown or reboot"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?(?:init|telinit)\s+[06]\b`), "system runlevel shutdown/reboot"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?systemctl\s+(?:poweroff|reboot|halt|kexec)\b`), "systemctl poweroff/reboot"},
	{regexp.MustCompile(`(?i)\b(?:format-volume|clear-disk|diskpart)\b`), "Windows disk or volume format/wipe"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*format(?:\.com)?\s+[a-z]:`), "format Windows drive"},
	{regexp.MustCompile(`(?i)\bcipher(?:\.exe)?\s+/w\b`), "wipe free disk space (cipher /w)"},
	{regexp.MustCompile(`(?i)\bvssadmin(?:\.exe)?\b[^\n]*\bdelete\s+shadows\b`), "delete Windows volume shadow copies"},
	{regexp.MustCompile(`(?i)\bwmic(?:\.exe)?\b[^\n]*\bshadowcopy\s+delete\b`), "delete Windows shadow copies (wmic)"},
	{regexp.MustCompile(`(?i)\bwbadmin(?:\.exe)?\b[^\n]*\bdelete\b`), "delete Windows backups (wbadmin)"},
	{regexp.MustCompile(`(?i)\bbcdedit(?:\.exe)?\b[^\n]*\s/set\b`), "modify Windows boot configuration"},
}

// Dangerous patterns flag commands that warrant Smart Guardian LLM review in
// auto_review mode, while leaving ordinary workspace/dev commands on the fast path
// (inspired by hermes-agent DANGEROUS_PATTERNS).
var dangerousCommandRules = []commandRiskRule{
	// Recursive / forced file deletion (POSIX + Windows)
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?rm(?:\.exe)?\s+(?:[^\n;|&]*\s)?(?:-[a-z]*r[a-z]*|--recursive)\b`), "recursive file deletion (rm -r)"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:sudo\s+)?rm(?:\.exe)?\s+(?:-\S+\s+)*["']?(?:[a-z]:)?/`), "delete path under filesystem root"},
	{regexp.MustCompile(`(?i)\bremove-item\b[^\n;|&]*\s-(?:r(?:ec(?:urse)?)?|fo(?:rce)?)\b`), "PowerShell recursive/forced delete (Remove-Item)"},
	{regexp.MustCompile(`(?i)\|\s*(?:remove-item|ri|del|erase|rd|rmdir)\b[^\n;|&]*\s-(?:r(?:ec(?:urse)?)?|fo(?:rce)?)\b`), "piped PowerShell destructive delete"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:del|erase|rd|rmdir)(?:\.exe)?\s+(?:/[a-z]\s+)*/[sq]\b`), "Windows recursive or quiet delete"},
	{regexp.MustCompile(`(?i)\bcmd(?:\.exe)?\s+/[ck]\s+[^\n]*\b(?:del|erase|rd|rmdir)\b`), "Windows cmd destructive delete"},
	{regexp.MustCompile(`(?i)\bfind\b[^\n;|&]*\s(?:-delete|-exec(?:dir)?\s+(?:/\S*/)?rm)\b`), "find bulk delete"},
	{regexp.MustCompile(`(?i)\bxargs\b[^\n;|&]*\brm\b`), "xargs bulk rm"},

	// Remote code execution & obfuscated shell pipes
	{regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n]*\|\s*(?:sudo\s+)?(?:ba|z|k|da)?sh\b`), "pipe remote content to shell"},
	{regexp.MustCompile(`(?i)\b(?:iwr|invoke-webrequest|invoke-restmethod|irm|curl|wget)\b[^\n]*\|\s*(?:iex|invoke-expression)\b`), "pipe remote content to PowerShell Invoke-Expression"},
	{regexp.MustCompile(`(?i)\b(?:iex|invoke-expression)\s*\(\s*(?:iwr|invoke-webrequest|invoke-restmethod|irm)\b`), "execute remote content via Invoke-Expression"},
	{regexp.MustCompile(`(?i)\b(?:powershell|pwsh)(?:\.exe)?\b[^\n]*\s-(?:encodedcommand|enc|e)\b`), "PowerShell encoded command execution"},
	{regexp.MustCompile(`(?i)\b(?:base64|base32|base16)\s+(?:-[dD]|--decode)\b[^\n]*\|\s*(?:ba|z|k|da)?sh\b`), "pipe decoded payload to shell"},
	{regexp.MustCompile(`(?i)\b(?:eval|source|\.)\s*["']?(?:\$\(|` + "`" + `)\s*(?:curl|wget)\b`), "execute remote content via command substitution"},
	{regexp.MustCompile(`(?i)[<>]&?\s*/dev/(?:tcp|udp)/`), "network socket shell redirection"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*(?:nc|ncat|netcat)(?:\.\w+)?\b[^\n;|&]*\s(?:-[a-zA-Z]*[ec]|--(?:sh-)?exec)\b`), "reverse shell via netcat"},

	// Privilege escalation, permissions, system services, registry, force kills
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*sudo\b`), "privileged execution (sudo)"},
	{regexp.MustCompile(`(?i)\bchmod\s+(?:-\S+\s+)*(?:777|666|[oa]\+[rwx]*w)\b`), "world-writable permissions (chmod)"},
	{regexp.MustCompile(`(?i)\bchown\s+(?:-\S*R|--recursive)\b[^\n;|&]*\broot\b`), "recursive chown to root"},
	{regexp.MustCompile(`(?i)\bicacls(?:\.exe)?\b[^\n]*\s(?:/grant\b[^\n]*\b(?:everyone|\*s-1-1-0)\b|/reset\b)`), "broad Windows ACL modification (icacls)"},
	{regexp.MustCompile(`(?i)\breg(?:\.exe)?\s+(?:delete|add|import|copy|restore|load|unload)\b`), "Windows registry modification (reg)"},
	{regexp.MustCompile(`(?i)\bregedit(?:\.exe)?\s+[/-]s\b`), "silent Windows registry import"},
	{regexp.MustCompile(`(?i)\b(?:set|new|remove)-itemproperty\b`), "PowerShell registry/property mutation"},
	{regexp.MustCompile(`(?i)(?:^|[\n;&|` + "`" + `(])\s*setx(?:\.exe)?\s+\S`), "persistent environment variable write (setx)"},
	{regexp.MustCompile(`(?i)\bsystemctl\s+(?:-\S+\s+)*(?:stop|restart|disable|mask)\b`), "stop or disable system service"},
	{regexp.MustCompile(`(?i)\bsc(?:\.exe)?\s+(?:stop|delete)\b`), "stop or delete Windows service"},
	{regexp.MustCompile(`(?i)\bstop-service\b[^\n;|&]*\s-f(?:orce)?\b`), "force stop Windows service"},
	{regexp.MustCompile(`(?i)\btaskkill(?:\.exe)?\b[^\n;|&]*\s/f\b`), "force kill process (taskkill /F)"},
	{regexp.MustCompile(`(?i)\bstop-process\b[^\n;|&]*\s-f(?:orce)?\b`), "force kill process (Stop-Process -Force)"},
	{regexp.MustCompile(`(?i)\b(?:pkill|killall|kill)\s+(?:-\S+\s+)*-(?:9|kill|sigkill)\b`), "force kill processes (SIGKILL)"},

	// Destructive Git & SQL operations
	{regexp.MustCompile(`(?i)\bgit\b[^\n;|&]*\bpush\b[^\n;|&]*(?:\s--force(?:-with-lease)?|\s-[a-z]*f[a-z]*\b)`), "git force push"},
	{regexp.MustCompile(`(?i)\bgit\b[^\n;|&]*\breset\s+--hard\b`), "git reset --hard (discards uncommitted changes)"},
	{regexp.MustCompile(`(?i)\bgit\b[^\n;|&]*\bclean\s+-[a-z]*f`), "git clean -f (deletes untracked files)"},
	{regexp.MustCompile(`(?i)\bdrop\s+(?:table|database)\b`), "SQL DROP TABLE/DATABASE"},
	{regexp.MustCompile(`(?i)\btruncate\s+(?:table\s+)?\w`), "SQL TRUNCATE"},
	{regexp.MustCompile(`(?i)\bdelete\s+from\b`), "SQL DELETE statement"},

	// Secrets, credentials, cloud IMDS, and sensitive file writes
	{regexp.MustCompile(`(?i)(?:169\.254\.169\.254|100\.100\.100\.200|metadata\.google\.internal|fd00:ec2::254)`), "cloud metadata credential endpoint access"},
	{regexp.MustCompile(`(?i)(?:~|\$home|\$\{home\})[\\/]\.ssh(?:[\\/]|$)|\busers[\\/][^\\/\s]+[\\/]\.ssh\b|\bid_(?:rsa|ed25519|ecdsa|dsa)\b`), "SSH key directory or private key access"},
	{regexp.MustCompile(`(?i)/etc/(?:shadow|passwd|sudoers)\b`), "system authentication file access"},
	{regexp.MustCompile(`(?i)(?:>>?|\btee\b)[^\n;|&]*(?:/etc/|/private/etc/|(?:~|\$home|\$\{home\})/\.(?:bashrc|zshrc|profile|bash_profile|zprofile|netrc|npmrc|pypirc|pgpass)|\.(?:env)(?:\.[^\s"'|;&<>]+)?(?:\s|$|[;&|<>]))`), "write to system, shell startup, or secret config file"},
	{regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n;|&]*(?:-[a-zA-Z]*[dFT]\b|--data\S*|--form\S*|--upload-file|--json)[^\n;|&]*(?:\.env\b|\.ssh|id_(?:rsa|ed25519)|credentials|\$\{?\w*(?:key|token|secret|passwd|password)\w*\}?)`), "potential credential upload via HTTP client"},

	// Container lifecycle disruption
	{regexp.MustCompile(`(?i)\bdocker(?:-compose|\s+compose)?\s+(?:-\S+\s+)*(?:down|stop|kill|restart|rm|system\s+prune|volume\s+(?:rm|prune))\b`), "Docker container/volume lifecycle mutation"},
	{regexp.MustCompile(`(?i)\b(?:docker_host|container_host)=\S+`), "remote container daemon redirect"},
}

var sensitiveFileNames = map[string]struct{}{
	".env":             {},
	".npmrc":           {},
	".netrc":           {},
	".pypirc":          {},
	".pgpass":          {},
	".git-credentials": {},
	".bashrc":          {},
	".zshrc":           {},
	".profile":         {},
	".bash_profile":    {},
	".zprofile":        {},
	".zshenv":          {},
	"id_rsa":           {},
	"id_ed25519":       {},
	"id_ecdsa":         {},
	"id_dsa":           {},
	"authorized_keys":  {},
	"known_hosts":      {},
}

func classifyToolActionRisk(invocation resolvedToolInvocation, params map[string]any, workingDir string) (toolRiskTier, string) {
	if invocation.isMCP {
		return toolRiskReview, "external MCP tool call"
	}
	switch invocation.toolName {
	case constants.ExecToolName:
		if invocation.command != "run" {
			return toolRiskReview, "exec tool action"
		}
		command := strings.TrimSpace(fmt.Sprintf("%v", params["command"]))
		if command == "" || command == "<nil>" {
			return toolRiskReview, "empty shell command"
		}
		return classifyCommandRisk(command)
	case "file_write", "file_edit":
		return classifyFileMutationRisk(params, workingDir)
	case constants.ScheduleToolName:
		return toolRiskReview, "scheduled task modification"
	case "browser":
		switch invocation.command {
		case "status", "snapshot", "wait_for":
			return toolRiskSafe, ""
		default:
			return toolRiskReview, "desktop browser automation action"
		}
	case "computer":
		switch invocation.command {
		case "observe", "list_windows", "list_apps", "wait":
			return toolRiskSafe, ""
		case "setup":
			switch params["action"] {
			case "status", "doctor":
				return toolRiskSafe, ""
			case "install":
				return toolRiskReview, "download and install cua-driver from github.com/trycua/cua"
			case "update":
				return toolRiskReview, "download and update cua-driver from github.com/trycua/cua"
			}
		}
		if params["delivery_mode"] == "foreground" || params["bring_to_front"] == true || invocation.command == "focus_app" {
			return toolRiskReview, "desktop UI automation action with a foreground focus switch"
		}
		return toolRiskReview, "desktop UI automation action"
	default:
		return toolRiskReview, fmt.Sprintf("approval-sensitive tool %s", invocation.toolName)
	}
}

func classifyCommandRisk(command string) (toolRiskTier, string) {
	if hasInvisibleControlRune(command) {
		return toolRiskReview, "invisible or bidirectional Unicode control character (possible obfuscation)"
	}
	normalized := strings.ReplaceAll(command, "\r\n", "\n")
	for _, rule := range hardlineCommandRules {
		if rule.pattern.MatchString(normalized) {
			return toolRiskHardline, rule.description
		}
	}
	for _, rule := range dangerousCommandRules {
		if rule.pattern.MatchString(normalized) {
			// For SQL DELETE, only flag when there is no WHERE clause on the statement.
			if rule.description == "SQL DELETE statement" && sqlDeleteHasWhere(normalized) {
				continue
			}
			return toolRiskReview, rule.description
		}
	}
	return toolRiskSafe, ""
}

func sqlDeleteHasWhere(command string) bool {
	lower := strings.ToLower(command)
	idx := strings.Index(lower, "delete from")
	if idx < 0 {
		return false
	}
	tail := lower[idx:]
	if cut := strings.IndexAny(tail, ";\n"); cut >= 0 {
		tail = tail[:cut]
	}
	return strings.Contains(tail, " where ")
}

func hasInvisibleControlRune(text string) bool {
	for _, r := range text {
		switch {
		case r == '\u200b', r == '\u200c', r == '\u200e', r == '\u200f',
			r == '\ufeff', r == '\u180e',
			(r >= '\u202a' && r <= '\u202e'),
			(r >= '\u2060' && r <= '\u2064'),
			(r >= '\u2066' && r <= '\u2069'),
			(r >= 0xE0000 && r <= 0xE007F):
			return true
		case r != '\n' && r != '\r' && r != '\t' && unicode.Is(unicode.Cf, r):
			return true
		}
	}
	return false
}

func classifyFileMutationRisk(params map[string]any, workingDir string) (toolRiskTier, string) {
	paths := extractMutationTargetPaths(params)
	if len(paths) == 0 {
		return toolRiskReview, "file mutation without explicit target path"
	}
	cwd := strings.TrimSpace(workingDir)
	for _, rawPath := range paths {
		if reason := sensitiveFilePathReason(rawPath); reason != "" {
			return toolRiskReview, reason
		}
		if cwd == "" || !isPathInsideWorkspace(cwd, rawPath) {
			return toolRiskReview, "file write or edit outside workspace directory"
		}
	}
	return toolRiskSafe, ""
}

func extractMutationTargetPaths(params map[string]any) []string {
	var paths []string
	single, _ := params["file_path"].(string)
	single = strings.TrimSpace(single)
	if params["writes"] == nil && params["edits"] == nil {
		single = tools.SingleFilePathParam(params)
	}
	if single != "" {
		paths = append(paths, single)
	}
	for _, key := range []string{"writes", "edits"} {
		rawList, ok := params[key]
		if !ok {
			continue
		}
		items, ok := rawList.([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if p, ok := entry["file_path"].(string); ok && strings.TrimSpace(p) != "" {
				paths = append(paths, strings.TrimSpace(p))
			}
		}
	}
	return paths
}

func sensitiveFilePathReason(rawPath string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	lower := strings.ToLower(normalized)
	base := strings.ToLower(filepath.Base(normalized))

	if _, ok := sensitiveFileNames[base]; ok {
		return "write to sensitive or credential file (" + base + ")"
	}
	if strings.HasPrefix(base, ".env.") && !strings.HasSuffix(base, ".example") && !strings.HasSuffix(base, ".sample") && !strings.HasSuffix(base, ".template") {
		return "write to environment secret file (" + base + ")"
	}
	if strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx") {
		return "write to private key or certificate file (" + base + ")"
	}
	for _, seg := range []string{"/.ssh/", "/.aws/", "/.kube/", "/.gnupg/", "/.docker/config.json", "/.config/gh/hosts.yml", "/etc/", "/private/etc/", "c:/windows/"} {
		if strings.Contains(lower, seg) || strings.HasPrefix(lower, strings.TrimPrefix(seg, "/")) {
			return "write to sensitive system or credential directory"
		}
	}
	return ""
}

func isPathInsideWorkspace(workingDir, targetPath string) bool {
	baseAbs, err := filepath.Abs(workingDir)
	if err != nil {
		return false
	}
	candidate := targetPath
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(baseAbs, candidate)
	}
	targetAbs, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	if resolvedBase, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseAbs = resolvedBase
	}
	if resolvedTarget, err := filepath.EvalSymlinks(targetAbs); err == nil {
		targetAbs = resolvedTarget
	} else if resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(targetAbs)); err == nil {
		targetAbs = filepath.Join(resolvedParent, filepath.Base(targetAbs))
	}
	if runtime.GOOS == "windows" {
		baseAbs = strings.ToLower(baseAbs)
		targetAbs = strings.ToLower(targetAbs)
	}
	rel, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// stripShellComments removes unquoted shell `# ...` comments before passing a
// command to the guardian LLM (defends against prompt injection in comments,
// inspired by hermes-agent approval_smart._strip_shell_comments).
func stripShellComments(command string) string {
	// Keep heredoc or complex shell expansion commands verbatim so we never drop data.
	if strings.Contains(command, "<<") {
		return command
	}
	var out strings.Builder
	out.Grow(len(command))
	inSingle := false
	inDouble := false
	escaped := false
	wordStart := true

	for i := 0; i < len(command); i++ {
		ch := command[i]
		if escaped {
			out.WriteByte(ch)
			escaped = false
			wordStart = false
			continue
		}
		if ch == '\\' && !inSingle {
			out.WriteByte(ch)
			escaped = true
			wordStart = false
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			out.WriteByte(ch)
			wordStart = false
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			out.WriteByte(ch)
			wordStart = false
			continue
		}
		if !inSingle && !inDouble && ch == '#' && wordStart {
			for i < len(command) && command[i] != '\n' {
				i++
			}
			if i < len(command) && command[i] == '\n' {
				out.WriteByte('\n')
				wordStart = true
			}
			continue
		}
		out.WriteByte(ch)
		if !inSingle && !inDouble {
			switch ch {
			case ' ', '\t', '\n', '\r', ';', '&', '|', '(', ')', '<', '>':
				wordStart = true
			default:
				wordStart = false
			}
		} else {
			wordStart = false
		}
	}
	return strings.TrimSpace(out.String())
}
