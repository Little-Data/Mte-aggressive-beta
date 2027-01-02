package plugins

import (
	"encoding/base64"
	"encoding/binary"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// TemplateVars supplies runtime values for MTE single-brace command placeholders:
// {file}, {relfile}, {dir}, {root}, {ext}, {line}, {selection}, {tabSize},
// {pluginDir}, and {input.<key>}.
type TemplateVars struct {
	File      string
	RelFile   string
	Dir       string
	Root      string
	Ext       string
	Line      int // 1-based line number; 0 produces "".
	Selection string
	TabSize   int
	PluginDir string
	Inputs    map[string]string
}

// ExpandArgs expands placeholders independently for each argv element without
// concatenating into a shell command string.
func ExpandArgs(args []string, vars TemplateVars) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = ExpandString(arg, vars)
	}
	return out
}

// ExpandEnv expands placeholders in each environment variable value.
func ExpandEnv(env map[string]string, vars TemplateVars) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = ExpandString(v, vars)
	}
	return out
}

// ExpandString performs single-pass placeholder expansion so values containing
// brace sequences are never re-expanded.
func ExpandString(s string, vars TemplateVars) string {
	if !strings.ContainsRune(s, '{') {
		return s
	}
	relFile, dir, ext, lineStr, tabSize := deriveTemplateFields(vars)

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		open := strings.IndexByte(s[i:], '{')
		if open < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+open])
		start := i + open
		closeIdx := strings.IndexByte(s[start+1:], '}')
		if closeIdx < 0 {
			b.WriteString(s[start:])
			break
		}
		token := s[start+1 : start+1+closeIdx]
		if val, ok := resolveToken(token, vars, relFile, dir, ext, lineStr, tabSize); ok {
			b.WriteString(val)
		} else {
			b.WriteString(s[start : start+2+closeIdx])
		}
		i = start + 2 + closeIdx
	}
	return b.String()
}

// BuildShellCommand safely constructs an OS shell invocation for shell:true
// plugin commands without interpolating untrusted placeholder values into
// shell syntax:
//
//   - On POSIX, a stack-based shell lexer tracks single quotes, double quotes,
//     nested $(...) and `...` command substitutions, backslash escapes, and #
//     comments. Dynamic values are passed as positional parameters to
//     `/bin/sh -c <script> -- <val1> <val2> ...` and referenced as `"${N}"`,
//     `${N}`, or `'"${N}"'` according to the active lexical frame.
//   - On Windows, dynamic values are passed via `_MTE_SH_N` environment
//     variables and referenced as `${env:_MTE_SH_N}` (or `$($env:_MTE_SH_N)` in
//     double quotes) inside a UTF-16LE Base64 `-EncodedCommand` script executed
//     by `powershell.exe -NoProfile -EncodedCommand <b64>`. Using `-EncodedCommand`
//     completely avoids `syscall.EscapeArg` / `cmd.exe /C` quote mangling in
//     both `os/exec` and ConPTY, while the UTF-8 encoding prologue prevents
//     OEM codepage mojibake on non-English Windows.
func BuildShellCommand(argv []string, vars TemplateVars, goos string) ([]string, map[string]string) {
	if len(argv) == 0 {
		return nil, nil
	}
	rawScript := strings.Join(argv, " ")
	relFile, dir, ext, lineStr, tabSize := deriveTemplateFields(vars)

	if goos == "windows" {
		return buildWindowsPowerShellCommand(rawScript, vars, relFile, dir, ext, lineStr, tabSize)
	}
	return buildPOSIXShellCommand(rawScript, vars, relFile, dir, ext, lineStr, tabSize), nil
}

func buildWindowsPowerShellCommand(rawScript string, vars TemplateVars, relFile, dir, ext, lineStr string, tabSize int) ([]string, map[string]string) {
	extraEnv := make(map[string]string)
	var b strings.Builder
	b.Grow(len(rawScript))

	inSingle := false
	inDouble := false
	atWordStart := true

	addEnv := func(val string) string {
		val = strings.ReplaceAll(val, "\x00", "")
		key := "_MTE_SH_" + strconv.Itoa(len(extraEnv))
		extraEnv[key] = val
		return key
	}

	for i := 0; i < len(rawScript); {
		ch := rawScript[i]

		// PowerShell line comments (# ... until newline) outside quotes.
		if !inSingle && !inDouble && atWordStart && ch == '#' {
			end := strings.IndexByte(rawScript[i:], '\n')
			if end < 0 {
				b.WriteString(rawScript[i:])
				break
			}
			b.WriteString(rawScript[i : i+end+1])
			i += end + 1
			atWordStart = true
			continue
		}

		// PowerShell backtick escape outside single quotes.
		if !inSingle && ch == '`' && i+1 < len(rawScript) {
			b.WriteByte(ch)
			b.WriteByte(rawScript[i+1])
			i += 2
			atWordStart = false
			continue
		}

		// Single-quoted string handling: if a single-quoted literal contains
		// any recognized placeholder, rewrite it into a safe PowerShell
		// expression so values are never interpolated as literal code.
		if !inDouble && !inSingle && ch == '\'' {
			end := findPowerShellSingleQuoteEnd(rawScript, i+1)
			if end > i {
				inner := rawScript[i+1 : end]
				if expr, hasPlaceholder := expandPowerShellSingleQuoted(inner, vars, relFile, dir, ext, lineStr, tabSize, addEnv); hasPlaceholder {
					b.WriteString(expr)
					i = end + 1
					atWordStart = false
					continue
				}
				b.WriteString(rawScript[i : end+1])
				i = end + 1
				atWordStart = false
				continue
			}
			inSingle = true
			b.WriteByte(ch)
			i++
			atWordStart = false
			continue
		}

		if !inSingle && ch == '"' {
			inDouble = !inDouble
			b.WriteByte(ch)
			i++
			atWordStart = false
			continue
		}

		if !inSingle && ch == '{' {
			if closeIdx := strings.IndexByte(rawScript[i+1:], '}'); closeIdx >= 0 {
				token := rawScript[i+1 : i+1+closeIdx]
				if val, ok := resolveToken(token, vars, relFile, dir, ext, lineStr, tabSize); ok {
					envKey := addEnv(val)
					if inDouble {
						b.WriteString("$($env:" + envKey + ")")
					} else {
						b.WriteString("${env:" + envKey + "}")
					}
					i += closeIdx + 2
					atWordStart = false
					continue
				}
			}
		}

		b.WriteByte(ch)
		if !inSingle && !inDouble {
			atWordStart = isShellWordBoundary(ch)
		} else {
			atWordStart = false
		}
		i++
	}

	if len(extraEnv) == 0 {
		extraEnv = nil
	}
	const psUTF8Prologue = "$OutputEncoding = [System.Text.UTF8Encoding]::new($false); try { [Console]::OutputEncoding = $OutputEncoding } catch {}; $Error.Clear()\n"
	encoded := encodePowerShellUTF16LEBase64(psUTF8Prologue + b.String())
	return []string{"powershell.exe", "-NoProfile", "-EncodedCommand", encoded}, extraEnv
}

func findPowerShellSingleQuoteEnd(s string, start int) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				i++ // Escaped '' inside PowerShell single quotes.
				continue
			}
			return i
		}
	}
	return -1
}

func expandPowerShellSingleQuoted(inner string, vars TemplateVars, relFile, dir, ext, lineStr string, tabSize int, addEnv func(string) string) (string, bool) {
	if !strings.ContainsRune(inner, '{') {
		return "", false
	}
	var parts []string
	hasPlaceholder := false
	literalStart := 0
	flushLiteral := func(end int) {
		if end > literalStart {
			parts = append(parts, "'"+inner[literalStart:end]+"'")
		}
	}
	for i := 0; i < len(inner); {
		if inner[i] == '{' {
			if closeIdx := strings.IndexByte(inner[i+1:], '}'); closeIdx >= 0 {
				token := inner[i+1 : i+1+closeIdx]
				if val, ok := resolveToken(token, vars, relFile, dir, ext, lineStr, tabSize); ok {
					hasPlaceholder = true
					flushLiteral(i)
					envKey := addEnv(val)
					parts = append(parts, "${env:"+envKey+"}")
					i += closeIdx + 2
					literalStart = i
					continue
				}
			}
		}
		i++
	}
	if !hasPlaceholder {
		return "", false
	}
	flushLiteral(len(inner))
	if len(parts) == 1 {
		return parts[0], true
	}
	return "$(" + strings.Join(parts, " + ") + ")", true
}

func encodePowerShellUTF16LEBase64(script string) string {
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, code := range u16 {
		binary.LittleEndian.PutUint16(buf[i*2:], code)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

type posixFrameKind uint8

const (
	posixTop posixFrameKind = iota
	posixDoubleQuote
	posixCmdSubst
	posixBacktick
)

type posixFrame struct {
	kind       posixFrameKind
	parenDepth int
}

func buildPOSIXShellCommand(rawScript string, vars TemplateVars, relFile, dir, ext, lineStr string, tabSize int) []string {
	var (
		b           strings.Builder
		posArgs     []string
		stack       = []posixFrame{{kind: posixTop}}
		inSingle    bool
		atWordStart = true
	)
	top := func() *posixFrame { return &stack[len(stack)-1] }
	inDouble := func() bool { return top().kind == posixDoubleQuote }

	b.Grow(len(rawScript))
	for i := 0; i < len(rawScript); {
		ch := rawScript[i]

		// Inside single quotes, everything is literal until the closing '\''.
		if inSingle {
			if ch == '\'' {
				inSingle = false
				b.WriteByte(ch)
				i++
				atWordStart = false
				continue
			}
			if ch == '{' {
				if closeIdx := strings.IndexByte(rawScript[i+1:], '}'); closeIdx >= 0 {
					token := rawScript[i+1 : i+1+closeIdx]
					if val, ok := resolveToken(token, vars, relFile, dir, ext, lineStr, tabSize); ok {
						val = strings.ReplaceAll(val, "\x00", "")
						posArgs = append(posArgs, val)
						ref := "${" + strconv.Itoa(len(posArgs)) + "}"
						b.WriteString(`'"` + ref + `"'`)
						i += closeIdx + 2
						continue
					}
				}
			}
			b.WriteByte(ch)
			i++
			continue
		}

		// POSIX # comment outside single/double quotes at word start.
		if !inDouble() && atWordStart && ch == '#' {
			end := strings.IndexByte(rawScript[i:], '\n')
			if end < 0 {
				b.WriteString(rawScript[i:])
				break
			}
			b.WriteString(rawScript[i : i+end+1])
			i += end + 1
			atWordStart = true
			continue
		}

		// Backslash escape outside single quotes.
		if ch == '\\' && i+1 < len(rawScript) {
			b.WriteByte(ch)
			b.WriteByte(rawScript[i+1])
			i += 2
			atWordStart = false
			continue
		}

		// Single quote starts only when not inside double quotes.
		if ch == '\'' && !inDouble() {
			inSingle = true
			b.WriteByte(ch)
			i++
			atWordStart = false
			continue
		}

		// Double quote opens/closes a double-quote frame.
		if ch == '"' {
			if inDouble() {
				stack = stack[:len(stack)-1]
			} else {
				stack = append(stack, posixFrame{kind: posixDoubleQuote})
			}
			b.WriteByte(ch)
			i++
			atWordStart = false
			continue
		}

		// $(...) command substitution opens a fresh unquoted lexical scope,
		// even when nested inside double quotes.
		if ch == '$' && i+1 < len(rawScript) && rawScript[i+1] == '(' {
			stack = append(stack, posixFrame{kind: posixCmdSubst})
			b.WriteString("$(")
			i += 2
			atWordStart = true
			continue
		}

		// Track nested parentheses inside $(...).
		if top().kind == posixCmdSubst {
			if ch == '(' {
				top().parenDepth++
				b.WriteByte(ch)
				i++
				atWordStart = true
				continue
			}
			if ch == ')' {
				if top().parenDepth > 0 {
					top().parenDepth--
				} else {
					stack = stack[:len(stack)-1]
				}
				b.WriteByte(ch)
				i++
				atWordStart = false
				continue
			}
		}

		// Backtick command substitution opens/closes a fresh unquoted scope.
		if ch == '`' {
			if top().kind == posixBacktick {
				stack = stack[:len(stack)-1]
				atWordStart = false
			} else {
				stack = append(stack, posixFrame{kind: posixBacktick})
				atWordStart = true
			}
			b.WriteByte(ch)
			i++
			continue
		}

		// Placeholder expansion.
		if ch == '{' {
			if closeIdx := strings.IndexByte(rawScript[i+1:], '}'); closeIdx >= 0 {
				token := rawScript[i+1 : i+1+closeIdx]
				if val, ok := resolveToken(token, vars, relFile, dir, ext, lineStr, tabSize); ok {
					val = strings.ReplaceAll(val, "\x00", "")
					posArgs = append(posArgs, val)
					ref := "${" + strconv.Itoa(len(posArgs)) + "}"
					if inDouble() {
						b.WriteString(ref)
					} else {
						b.WriteString(`"` + ref + `"`)
					}
					i += closeIdx + 2
					atWordStart = false
					continue
				}
			}
		}

		b.WriteByte(ch)
		if !inDouble() {
			atWordStart = isShellWordBoundary(ch)
		} else {
			atWordStart = false
		}
		i++
	}

	shellArgv := make([]string, 0, 4+len(posArgs))
	shellArgv = append(shellArgv, "/bin/sh", "-c", b.String())
	if len(posArgs) > 0 {
		shellArgv = append(shellArgv, "--")
		shellArgv = append(shellArgv, posArgs...)
	}
	return shellArgv
}

func isShellWordBoundary(ch byte) bool {
	switch ch {
	case ' ', '\t', '\n', '\r', ';', '|', '&', '(', ')':
		return true
	default:
		return false
	}
}

func deriveTemplateFields(vars TemplateVars) (relFile, dir, ext, lineStr string, tabSize int) {
	relFile = vars.RelFile
	if relFile == "" && vars.File != "" {
		relFile = vars.File
		if vars.Root != "" {
			if r, err := filepath.Rel(vars.Root, vars.File); err == nil {
				relFile = r
			}
		}
	}
	dir = vars.Dir
	if dir == "" && vars.File != "" {
		dir = filepath.Dir(vars.File)
	}
	ext = vars.Ext
	if ext == "" && vars.File != "" {
		ext = filepath.Ext(vars.File)
	}
	tabSize = vars.TabSize
	if tabSize <= 0 {
		tabSize = 4
	}
	if vars.Line > 0 {
		lineStr = strconv.Itoa(vars.Line)
	}
	return relFile, dir, ext, lineStr, tabSize
}

func resolveToken(token string, vars TemplateVars, relFile, dir, ext, lineStr string, tabSize int) (string, bool) {
	switch token {
	case "file":
		return vars.File, true
	case "relfile":
		return relFile, true
	case "dir":
		return dir, true
	case "root":
		return vars.Root, true
	case "ext":
		return ext, true
	case "line":
		return lineStr, true
	case "selection":
		return vars.Selection, true
	case "tabSize":
		return strconv.Itoa(tabSize), true
	case "pluginDir":
		return vars.PluginDir, true
	}
	if key, ok := strings.CutPrefix(token, "input."); ok && key != "" {
		if vars.Inputs != nil {
			if v, exists := vars.Inputs[key]; exists {
				return v, true
			}
		}
		return "", true
	}
	return "", false
}

// ExtractInputKeys scans command arguments, cwd, and env values for
// {input.<key>} placeholders and returns unique keys in encounter order.
func ExtractInputKeys(args []string, cwd string, env map[string]string) []string {
	var keys []string
	scan := func(s string) {
		for i := 0; i < len(s); {
			open := strings.Index(s[i:], "{input.")
			if open < 0 {
				break
			}
			start := i + open + len("{input.")
			closeIdx := strings.IndexByte(s[start:], '}')
			if closeIdx < 0 {
				break
			}
			key := s[start : start+closeIdx]
			if key != "" && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
			i = start + closeIdx + 1
		}
	}
	for _, a := range args {
		scan(a)
	}
	scan(cwd)
	if len(env) > 0 {
		envKeys := make([]string, 0, len(env))
		for k := range env {
			envKeys = append(envKeys, k)
		}
		slices.Sort(envKeys)
		for _, k := range envKeys {
			scan(env[k])
		}
	}
	return keys
}
