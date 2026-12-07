package blade

import (
	"regexp"
	"strings"
)

var (
	guardPattern    = regexp.MustCompile(`^if\s*\(\s*!\s*function_exists\s*\(\s*['"]\\?([A-Za-z_]\w*)['"]\s*\)\s*\)\s*\{`)
	functionPattern = regexp.MustCompile(`^function\s+([A-Za-z_]\w*)\s*\(`)
)

// skipQuotedOrComment returns the index after the string or comment that starts
// at i, or i when neither does.
func skipQuotedOrComment(code string, i int) int {
	switch {
	case code[i] == '\'' || code[i] == '"':
		if next := skipString(code, i); next >= 0 {
			return next
		}
		return len(code)
	case code[i] == '#' || strings.HasPrefix(code[i:], "//"):
		if end := strings.IndexByte(code[i:], '\n'); end >= 0 {
			return i + end + 1
		}
		return len(code)
	case strings.HasPrefix(code[i:], "/*"):
		if end := strings.Index(code[i+2:], "*/"); end >= 0 {
			return i + end + 4
		}
		return len(code)
	}
	return i
}

// skipBlank returns the index after whitespace and comments.
func skipBlank(code string, i int) int {
	for i < len(code) {
		if strings.IndexByte(" \t\r\n", code[i]) >= 0 {
			i++
		} else if code[i] == '\'' || code[i] == '"' {
			break
		} else if next := skipQuotedOrComment(code, i); next != i {
			i = next
		} else {
			break
		}
	}
	return i
}

// closingBrace returns the index of the brace that closes the one at open, or -1.
func closingBrace(code string, open int) int {
	depth := 0
	for i := open; i < len(code); {
		if next := skipQuotedOrComment(code, i); next != i {
			i = next
			continue
		}
		switch code[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// guardedFunction returns the length of the declaration
// `if (! function_exists('name')) { function name(...) {...} }` at the start of
// code, or 0.
func guardedFunction(code string) int {
	guard := guardPattern.FindStringSubmatch(code)
	if guard == nil {
		return 0
	}
	open := len(guard[0]) - 1
	end := closingBrace(code, open)
	if end < 0 {
		return 0
	}
	start := skipBlank(code, open+1)
	function := functionPattern.FindStringSubmatch(code[start:])
	if function == nil || !strings.EqualFold(function[1], guard[1]) {
		return 0
	}
	paren := start + len(function[0]) - 1
	parameters := matchingParen(code[paren:])
	if parameters < 0 {
		return 0
	}
	body := paren + parameters + 1
	for body < len(code) && code[body] != '{' {
		body++
	}
	if body >= end {
		return 0
	}
	bodyEnd := closingBrace(code, body)
	// Nothing but the one function may be inside the guard.
	if bodyEnd < 0 || skipBlank(code, bodyEnd+1) != end {
		return 0
	}
	return end + 1
}

// dropGuardedFunctions removes the helpers a view declares for itself. Their
// PHP is not run: the program provides them in Env.Functions.
func dropGuardedFunctions(code string) string {
	if !strings.Contains(code, "function_exists") {
		return code
	}
	var out strings.Builder
	for i := 0; i < len(code); {
		if next := skipQuotedOrComment(code, i); next != i {
			out.WriteString(code[i:next])
			i = next
			continue
		}
		if i == 0 || (!isASCIIWord(code[i-1]) && code[i-1] != '$') {
			if n := guardedFunction(code[i:]); n > 0 {
				i += n
				continue
			}
		}
		out.WriteByte(code[i])
		i++
	}
	return out.String()
}
