package supervisor

import (
	"regexp"
	"strings"
)

var (
	cursorLineBreakPattern = regexp.MustCompile(`\x1b\[\d*(?:;\d*)?[Hf]|\x1b\[\d*[EB]`)
	cursorForwardPattern   = regexp.MustCompile(`\x1b\[(\d*)C`)
	csiPattern             = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	oscPattern             = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	escSinglePattern       = regexp.MustCompile(`\x1b[@-Z\\-_]`)
	serverVersionPattern   = regexp.MustCompile(`(?i)Server version:\s+([^\s]+)`)
	cliVersionPattern      = regexp.MustCompile(`(?i)CLI version:\s+([^\s]+)`)
	hubURLPattern          = regexp.MustCompile(`(https?://[^\s]+/#t=([a-fA-F0-9]+))`)
	tokenMaskPattern       = regexp.MustCompile(`#t=[a-fA-F0-9]+`)
)

// ParsedOutput holds metadata extracted from a single agy --hub output line.
type ParsedOutput struct {
	ServerVersion string
	CLIVersion    string
	HubURL        string
	HubToken      string
}

// NormalizePTYLines converts ConPTY/VT100 cursor-positioning sequences into
// standard newlines so chunked PTY output splits cleanly into logical lines.
func NormalizePTYLines(chunk string) string {
	return cursorLineBreakPattern.ReplaceAllString(chunk, "\n")
}

// StripANSI removes ANSI/VT100/OSC escape sequences (including ConPTY cursor moves)
// and trailing carriage returns from a line.
func StripANSI(line string) string {
	cleaned := oscPattern.ReplaceAllString(line, "")
	cleaned = cursorForwardPattern.ReplaceAllString(cleaned, " ")
	cleaned = csiPattern.ReplaceAllString(cleaned, "")
	cleaned = escSinglePattern.ReplaceAllString(cleaned, "")
	cleaned = strings.ReplaceAll(cleaned, "\r", "")
	return strings.TrimRight(cleaned, "\n")
}

// ParseLine extracts version and hub URL/token fields from an agy stdout/stderr line.
func ParseLine(rawLine string) ParsedOutput {
	line := StripANSI(rawLine)
	var out ParsedOutput
	if m := serverVersionPattern.FindStringSubmatch(line); len(m) == 2 {
		out.ServerVersion = strings.TrimSpace(m[1])
	}
	if m := cliVersionPattern.FindStringSubmatch(line); len(m) == 2 {
		out.CLIVersion = strings.TrimSpace(m[1])
	}
	if m := hubURLPattern.FindStringSubmatch(line); len(m) == 3 {
		out.HubURL = strings.TrimSpace(m[1])
		out.HubToken = strings.TrimSpace(m[2])
	}
	return out
}

// SanitizeLine strips ANSI codes and redacts any #t=<token> query fragments so
// live logs never expose raw Hub authentication tokens.
func SanitizeLine(rawLine string) string {
	line := StripANSI(rawLine)
	return tokenMaskPattern.ReplaceAllString(line, "#t=********")
}
