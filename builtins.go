package blade

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// PHP constants that templates pass to functions.
var builtinConstants = map[string]int64{
	"JSON_HEX_TAG": 1, "JSON_HEX_AMP": 2, "JSON_HEX_APOS": 4, "JSON_HEX_QUOT": 8,
	"JSON_PRETTY_PRINT": 128, "JSON_UNESCAPED_SLASHES": 64, "JSON_UNESCAPED_UNICODE": 256, "JSON_THROW_ON_ERROR": 4194304,
	"ENT_QUOTES": 3, "ENT_COMPAT": 2, "ENT_NOQUOTES": 0,
}

func listOfStrings(items []string) Val {
	entries := make([]Entry, len(items))
	for i, item := range items {
		entries[i] = Entry{Key: IntKey(int64(i)), Val: StrVal(item)}
	}
	return ArrayVal(entries)
}

func list(items []Val) Val {
	entries := make([]Entry, len(items))
	for i, item := range items {
		entries[i] = Entry{Key: IntKey(int64(i)), Val: item}
	}
	return ArrayVal(entries)
}

// entriesOf returns the elements of an array or iterable object.
func entriesOf(v Val) ([]Entry, bool) {
	switch v.Kind {
	case KindArray:
		return v.Array, true
	case KindObject:
		if it, ok := v.Obj.(Iterable); ok {
			return it.Entries(), true
		}
	}
	return nil, false
}

func flatten(v Val, out []Val) []Val {
	if entries, ok := entriesOf(v); ok {
		for _, e := range entries {
			out = flatten(e.Val, out)
		}
		return out
	}
	return append(out, v)
}

// stringArgs converts the first n arguments to PHP strings.
func stringArgs(args []Val, n int) ([]string, error) {
	out := make([]string, n)
	for i := 0; i < n && i < len(args); i++ {
		s, err := args[i].ToPHPString()
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

type builtin struct {
	min int
	fn  func(args []Val, env Env) (Val, error)
}

// onString builds a builtin that maps one string.
func onString(f func(string) string) builtin {
	return builtin{1, func(args []Val, _ Env) (Val, error) {
		s, err := args[0].ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		return StrVal(f(s)), nil
	}}
}

// onStrings builds a builtin that takes n strings.
func onStrings(n int, f func([]string) Val) builtin {
	return builtin{n, func(args []Val, _ Env) (Val, error) {
		s, err := stringArgs(args, n)
		if err != nil {
			return NullVal(), err
		}
		return f(s), nil
	}}
}

func isKind(kinds ...Kind) builtin {
	return builtin{1, func(args []Val, _ Env) (Val, error) {
		return BoolVal(slices.Contains(kinds, args[0].Kind)), nil
	}}
}

func trimmer(f func(string, string) string) builtin {
	return builtin{1, func(args []Val, _ Env) (Val, error) {
		s, err := stringArgs(args, 2)
		if err != nil {
			return NullVal(), err
		}
		cut := " \t\n\r\x00\x0b"
		if len(args) > 1 {
			cut = s[1]
		}
		return StrVal(f(s[0], cut)), nil
	}}
}

func rounder(f func(float64) float64) builtin {
	return builtin{1, func(args []Val, _ Env) (Val, error) {
		n, err := toNumber(args[0])
		if err != nil {
			return NullVal(), err
		}
		x, _ := n.asFloat64()
		return FloatVal(f(x)), nil
	}}
}

func upperFirst(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}

func ucwords(s string) string {
	b := []byte(s)
	start := true
	for i, c := range b {
		if start && c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
		start = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
	}
	return string(b)
}

func urlEncode(s string, raw bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case isASCIIWord(c) || c == '-' || c == '.' || (raw && c == '~'):
			b.WriteByte(c)
		case c == ' ' && !raw:
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// substring mirrors PHP substr/mb_substr over a slice of bytes or runes.
func substring[T byte | rune](s []T, args []Val) []T {
	start := int(ToPHPInt(args[1]))
	if start < 0 {
		start = max(len(s)+start, 0)
	}
	start = min(start, len(s))
	end := len(s)
	if len(args) > 2 && !args[2].IsNull() {
		n := int(ToPHPInt(args[2]))
		if n < 0 {
			end = max(len(s)+n, start)
		} else {
			end = min(start+n, len(s))
		}
	}
	return s[start:end]
}

func roundPlaces(x float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	scaled := x * scale
	// Drop binary noise first, so that 1.005 rounds to 1.01 as in PHP.
	if clean, err := strconv.ParseFloat(strconv.FormatFloat(scaled, 'g', 15, 64), 64); err == nil {
		scaled = clean
	}
	return math.Round(scaled) / scale
}

func numberFormat(args []Val) (Val, error) {
	n, err := toNumber(args[0])
	if err != nil {
		return NullVal(), err
	}
	x, _ := n.asFloat64()
	decimals, point, separator := 0, ".", ","
	if len(args) > 1 {
		decimals = max(int(ToPHPInt(args[1])), 0)
	}
	s, err := stringArgs(args, 4)
	if err != nil {
		return NullVal(), err
	}
	if len(args) > 2 && !args[2].IsNull() {
		point = s[2]
	}
	if len(args) > 3 && !args[3].IsNull() {
		separator = s[3]
	}
	rounded := roundPlaces(x, decimals)
	text := strconv.FormatFloat(math.Abs(rounded), 'f', decimals, 64)
	whole, fraction, _ := strings.Cut(text, ".")
	var b strings.Builder
	if rounded < 0 {
		b.WriteByte('-')
	}
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteString(separator)
		}
		b.WriteRune(c)
	}
	if decimals > 0 {
		b.WriteString(point + fraction)
	}
	return StrVal(b.String()), nil
}

// phpSprintf mirrors PHP sprintf for %s %d %i %u %f %F %e %x %X %o %b %c %%,
// with flags, width, precision and positions such as %2$s.
func phpSprintf(format string, args []Val) (string, error) {
	var out strings.Builder
	next := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			out.WriteByte(format[i])
			continue
		}
		i++
		if i >= len(format) {
			return "", NewError("Missing format specifier at end of string")
		}
		if format[i] == '%' {
			out.WriteByte('%')
			continue
		}
		position := -1
		j := i
		for j < len(format) && format[j] >= '0' && format[j] <= '9' {
			j++
		}
		if j > i && j < len(format) && format[j] == '$' {
			n, _ := strconv.Atoi(format[i:j])
			position, i = n-1, j+1
		}
		left, plus, pad := false, false, byte(' ')
	flags:
		for ; i < len(format); i++ {
			switch format[i] {
			case '-':
				left = true
			case '+':
				plus = true
			case '0':
				pad = '0'
			case ' ':
				pad = ' '
			case '\'':
				if i+1 < len(format) {
					i++
					pad = format[i]
				}
			default:
				break flags
			}
		}
		number := func() int {
			n := 0
			for i < len(format) && format[i] >= '0' && format[i] <= '9' {
				n = n*10 + int(format[i]-'0')
				i++
			}
			return n
		}
		width, precision := number(), -1
		if i < len(format) && format[i] == '.' {
			i++
			precision = number()
		}
		if i >= len(format) {
			return "", NewError("Missing format specifier at end of string")
		}
		if position < 0 {
			position = next
			next++
		}
		if position >= len(args) || position < 0 {
			return "", NewError(fmt.Sprintf("%d arguments are required, %d given", position+2, len(args)+1))
		}
		arg := args[position]
		var text string
		switch verb := format[i]; verb {
		case 's':
			s, err := arg.ToPHPString()
			if err != nil {
				return "", err
			}
			if precision >= 0 && precision < len(s) {
				s = s[:precision]
			}
			text = s
		case 'd', 'i', 'u':
			text = strconv.FormatInt(ToPHPInt(arg), 10)
		case 'f', 'F', 'e':
			n, err := toNumber(arg)
			if err != nil {
				return "", err
			}
			x, _ := n.asFloat64()
			if precision < 0 {
				precision = 6
			}
			fmtByte := verb
			if verb == 'F' {
				fmtByte = 'f'
			}
			if fmtByte == 'f' {
				x = roundPlaces(x, precision)
			}
			text = strconv.FormatFloat(x, fmtByte, precision, 64)
		case 'x', 'X', 'o', 'b':
			base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'b': 2}[verb]
			text = strconv.FormatUint(uint64(ToPHPInt(arg)), base)
			if verb == 'X' {
				text = strings.ToUpper(text)
			}
		case 'c':
			text = string([]byte{byte(ToPHPInt(arg))})
		default:
			return "", NewError(fmt.Sprintf("Unknown format specifier \"%c\"", verb))
		}
		if plus && strings.IndexByte("difFe", format[i]) >= 0 && !strings.HasPrefix(text, "-") {
			text = "+" + text
		}
		if fill := width - len(text); fill > 0 {
			switch {
			case left:
				text += strings.Repeat(" ", fill)
			case pad == '0' && (strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+")):
				text = text[:1] + strings.Repeat("0", fill) + text[1:]
			default:
				text = strings.Repeat(string([]byte{pad}), fill) + text
			}
		}
		out.WriteString(text)
	}
	return out.String(), nil
}

// jsonEncode mirrors PHP json_encode with the escaping flags.
func jsonEncode(b *strings.Builder, v Val, flags int64, depth int) error {
	if depth > 512 {
		return NewError("json_encode(): maximum stack depth exceeded")
	}
	switch v.Kind {
	case KindNull:
		b.WriteString("null")
	case KindBool:
		b.WriteString(strconv.FormatBool(v.Bool))
	case KindInt:
		b.WriteString(strconv.FormatInt(v.Int, 10))
	case KindFloat:
		raw, err := json.Marshal(v.Float)
		if err != nil {
			return NewError("json_encode(): Inf and NaN cannot be JSON encoded")
		}
		b.Write(raw)
	case KindStr:
		jsonString(b, v.Str, flags)
	case KindDate:
		s, err := v.Date.Format("Y-m-d H:i:s")
		if err != nil {
			return err
		}
		jsonString(b, s, flags)
	case KindArray:
		isList := true
		for i, e := range v.Array {
			if !e.Key.Equal(IntKey(int64(i))) {
				isList = false
				break
			}
		}
		open, end := byte('{'), byte('}')
		if isList {
			open, end = '[', ']'
		}
		b.WriteByte(open)
		for i, e := range v.Array {
			if i > 0 {
				b.WriteByte(',')
			}
			if !isList {
				jsonString(b, e.Key.String(), flags)
				b.WriteByte(':')
			}
			if err := jsonEncode(b, e.Val, flags, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(end)
	case KindObject:
		if m, ok := v.Obj.(json.Marshaler); ok {
			raw, err := m.MarshalJSON()
			if err != nil {
				return NewError("json_encode(): " + err.Error())
			}
			b.Write(raw)
			return nil
		}
		if r, ok := v.Obj.(*Record); ok && len(r.Properties) > 0 {
			keys := make([]string, 0, len(r.Properties))
			for k := range r.Properties {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			b.WriteByte('{')
			for i, k := range keys {
				if i > 0 {
					b.WriteByte(',')
				}
				jsonString(b, k, flags)
				b.WriteByte(':')
				if err := jsonEncode(b, r.Properties[k], flags, depth+1); err != nil {
					return err
				}
			}
			b.WriteByte('}')
			return nil
		}
		if entries, ok := entriesOf(v); ok && len(entries) > 0 {
			return jsonEncode(b, ArrayVal(entries), flags, depth+1)
		}
		b.WriteString("{}")
	}
	return nil
}

func jsonString(b *strings.Builder, s string, flags int64) {
	hex := func(flag int64, plain string, r rune) {
		if flags&flag != 0 {
			fmt.Fprintf(b, `\u%04X`, r)
		} else {
			b.WriteString(plain)
		}
	}
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			if flags&8 != 0 {
				b.WriteString(`\u0022`)
			} else {
				b.WriteString(`\"`)
			}
		case '\\':
			b.WriteString(`\\`)
		case '/':
			if flags&64 != 0 {
				b.WriteByte('/')
			} else {
				b.WriteString(`\/`)
			}
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '<':
			hex(1, "<", r)
		case '>':
			hex(1, ">", r)
		case '&':
			hex(2, "&", r)
		case '\'':
			hex(4, "'", r)
		default:
			switch {
			case r < 0x20:
				fmt.Fprintf(b, `\u%04x`, r)
			case r < utf8.RuneSelf || (flags&256 != 0 && r != '\u2028' && r != '\u2029'):
				b.WriteRune(r)
			case r > 0xffff:
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(b, `\u%04x\u%04x`, hi, lo)
			default:
				fmt.Fprintf(b, `\u%04x`, r)
			}
		}
	}
	b.WriteByte('"')
}

// EscapeOnce implements PHP e($value, false): like Escape, but an entity that is
// already encoded stays as it is.
func EscapeOnce(text string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(text, '&')
		if i < 0 {
			b.WriteString(Escape(text))
			return b.String()
		}
		b.WriteString(Escape(text[:i]))
		text = text[i:]
		if end := strings.IndexByte(text, ';'); end > 1 && end <= 32 && isEntity(text[:end+1]) {
			b.WriteString(text[:end+1])
			text = text[end+1:]
			continue
		}
		b.WriteString("&amp;")
		text = text[1:]
	}
}

func isEntity(s string) bool {
	body := s[1 : len(s)-1]
	if digits, ok := strings.CutPrefix(body, "#"); ok {
		base := 10
		if hex, ok := strings.CutPrefix(strings.ToLower(digits), "x"); ok {
			digits, base = hex, 16
		}
		_, err := strconv.ParseUint(digits, base, 32)
		return err == nil
	}
	for i := 0; i < len(body); i++ {
		if !isASCIIWord(body[i]) {
			return false
		}
	}
	decoded := html.UnescapeString(s)
	return decoded != s && !strings.HasSuffix(decoded, ";")
}

// escapeValue is what {{ }} does with a value.
func escapeValue(v Val, env Env) (string, error) {
	if v.Kind == KindArray {
		return "", NewError("htmlspecialchars(): Argument #1 ($string) must be of type string, array given")
	}
	text, err := v.ToPHPString()
	if err != nil || v.Safe {
		return text, err
	}
	if env.NoDoubleEncode {
		return EscapeOnce(text), nil
	}
	return Escape(text), nil
}

var builtins map[string]builtin

func init() {
	count := builtin{1, func(args []Val, _ Env) (Val, error) {
		entries, ok := entriesOf(args[0])
		if !ok {
			return NullVal(), NewError("count(): Argument #1 ($value) must be of type Countable|array")
		}
		return IntVal(int64(len(entries))), nil
	}}
	implode := builtin{1, func(args []Val, _ Env) (Val, error) {
		glue, pieces := StrVal(""), args[0]
		if len(args) > 1 {
			glue, pieces = args[0], args[1]
			if glue.Kind == KindArray {
				glue, pieces = pieces, glue
			}
		}
		sep, err := glue.ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		entries, _ := entriesOf(pieces)
		parts := make([]string, len(entries))
		for i, e := range entries {
			if parts[i], err = e.Val.ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		return StrVal(strings.Join(parts, sep)), nil
	}}
	keyExists := builtin{2, func(args []Val, _ Env) (Val, error) {
		key, err := KeyFromVal(args[0])
		if err != nil {
			return NullVal(), err
		}
		_, ok := args[1].Get(key)
		return BoolVal(ok), nil
	}}
	extreme := func(sign int) builtin {
		return builtin{1, func(args []Val, _ Env) (Val, error) {
			if len(args) == 1 {
				entries, ok := entriesOf(args[0])
				if !ok || len(entries) == 0 {
					return NullVal(), NewError("max()/min(): Argument #1 must contain at least one element")
				}
				args = arrayValues(ArrayVal(entries))
			}
			best := args[0]
			for _, v := range args[1:] {
				if compareValues(v, best)*sign > 0 {
					best = v
				}
			}
			return best, nil
		}}
	}

	builtins = map[string]builtin{
		"count": count, "sizeof": count,
		"implode": implode, "join": implode,
		"array_key_exists": keyExists, "key_exists": keyExists,
		"max": extreme(1), "min": extreme(-1),

		"strtolower":    onString(strings.ToLower),
		"strtoupper":    onString(strings.ToUpper),
		"mb_strtolower": onString(strings.ToLower),
		"mb_strtoupper": onString(strings.ToUpper),
		"ucfirst":       onString(upperFirst),
		"lcfirst": onString(func(s string) string {
			r, n := utf8.DecodeRuneInString(s)
			if n == 0 {
				return s
			}
			return string(unicode.ToLower(r)) + s[n:]
		}),
		"ucwords":       onString(ucwords),
		"urlencode":     onString(func(s string) string { return urlEncode(s, false) }),
		"rawurlencode":  onString(func(s string) string { return urlEncode(s, true) }),
		"base64_encode": onString(func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }),
		"nl2br": onString(func(s string) string {
			return strings.ReplaceAll(s, "\n", "<br />\n")
		}),
		"trim":  trimmer(strings.Trim),
		"ltrim": trimmer(strings.TrimLeft),
		"rtrim": trimmer(strings.TrimRight),

		"strlen":    onStrings(1, func(s []string) Val { return IntVal(int64(len(s[0]))) }),
		"mb_strlen": onStrings(1, func(s []string) Val { return IntVal(int64(utf8.RuneCountInString(s[0]))) }),
		"strpos": onStrings(2, func(s []string) Val {
			if i := strings.Index(s[0], s[1]); i >= 0 {
				return IntVal(int64(i))
			}
			return BoolVal(false)
		}),
		"substr_count": onStrings(2, func(s []string) Val {
			if s[1] == "" {
				return IntVal(0)
			}
			return IntVal(int64(strings.Count(s[0], s[1])))
		}),
		"str_contains":    onStrings(2, func(s []string) Val { return BoolVal(strings.Contains(s[0], s[1])) }),
		"str_starts_with": onStrings(2, func(s []string) Val { return BoolVal(strings.HasPrefix(s[0], s[1])) }),
		"str_ends_with":   onStrings(2, func(s []string) Val { return BoolVal(strings.HasSuffix(s[0], s[1])) }),
		"str_repeat": {2, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			n := ToPHPInt(args[1])
			if err != nil || n < 0 || n*int64(len(s)) > 1<<24 {
				return NullVal(), NewError("str_repeat(): invalid arguments")
			}
			return StrVal(strings.Repeat(s, int(n))), nil
		}},
		"substr": {2, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			return StrVal(string(substring([]byte(s), args))), nil
		}},
		"mb_substr": {2, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			return StrVal(string(substring([]rune(s), args))), nil
		}},
		"str_replace": {3, func(args []Val, _ Env) (Val, error) {
			subject, err := args[2].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			search := []Val{args[0]}
			if entries, ok := entriesOf(args[0]); ok {
				search = arrayValues(ArrayVal(entries))
			}
			replacements, many := entriesOf(args[1])
			for i, s := range search {
				from, err := s.ToPHPString()
				if err != nil {
					return NullVal(), err
				}
				to := args[1]
				if many {
					to = StrVal("")
					if i < len(replacements) {
						to = replacements[i].Val
					}
				}
				with, err := to.ToPHPString()
				if err != nil {
					return NullVal(), err
				}
				if from != "" {
					subject = strings.ReplaceAll(subject, from, with)
				}
			}
			return StrVal(subject), nil
		}},
		"explode": {2, func(args []Val, _ Env) (Val, error) {
			s, err := stringArgs(args, 2)
			if err != nil || s[0] == "" {
				return NullVal(), NewError("explode(): Argument #1 ($separator) cannot be empty")
			}
			return listOfStrings(strings.Split(s[1], s[0])), nil
		}},
		"sprintf": {1, func(args []Val, _ Env) (Val, error) {
			format, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			out, err := phpSprintf(format, args[1:])
			return StrVal(out), err
		}},
		"number_format": {1, func(args []Val, _ Env) (Val, error) { return numberFormat(args) }},
		"round": {1, func(args []Val, _ Env) (Val, error) {
			n, err := toNumber(args[0])
			if err != nil {
				return NullVal(), err
			}
			x, _ := n.asFloat64()
			places := 0
			if len(args) > 1 {
				places = int(ToPHPInt(args[1]))
			}
			return FloatVal(roundPlaces(x, places)), nil
		}},
		"floor": rounder(math.Floor),
		"ceil":  rounder(math.Ceil),
		"abs": {1, func(args []Val, _ Env) (Val, error) {
			n, err := toNumber(args[0])
			if err != nil {
				return NullVal(), err
			}
			if n.Kind == KindInt {
				return IntVal(max(n.Int, -n.Int)), nil
			}
			return FloatVal(math.Abs(n.Float)), nil
		}},
		"intval":  {1, func(args []Val, _ Env) (Val, error) { return IntVal(ToPHPInt(args[0])), nil }},
		"strval":  onString(func(s string) string { return s }),
		"boolval": {1, func(args []Val, _ Env) (Val, error) { return BoolVal(args[0].IsTruthy()), nil }},

		"is_array":  isKind(KindArray),
		"is_string": isKind(KindStr),
		"is_int":    isKind(KindInt),
		"is_float":  isKind(KindFloat),
		"is_bool":   isKind(KindBool),
		"is_null":   isKind(KindNull),
		"is_object": isKind(KindObject, KindDate),
		"is_numeric": {1, func(args []Val, _ Env) (Val, error) {
			_, ok := numericValue(args[0])
			return BoolVal(ok && args[0].Kind != KindNull && args[0].Kind != KindBool), nil
		}},

		"in_array": {2, func(args []Val, _ Env) (Val, error) {
			entries, ok := entriesOf(args[1])
			if !ok {
				return NullVal(), NewError("in_array(): Argument #2 ($haystack) must be of type array")
			}
			strict := len(args) > 2 && args[2].IsTruthy()
			for _, e := range entries {
				if (strict && e.Val.StrictEq(args[0])) || (!strict && e.Val.LooseEq(args[0])) {
					return BoolVal(true), nil
				}
			}
			return BoolVal(false), nil
		}},
		"array_keys": {1, func(args []Val, _ Env) (Val, error) {
			entries, _ := entriesOf(args[0])
			keys := make([]Val, len(entries))
			for i, e := range entries {
				keys[i] = keyToVal(e.Key)
			}
			return list(keys), nil
		}},
		"array_values": {1, func(args []Val, _ Env) (Val, error) {
			entries, _ := entriesOf(args[0])
			return list(arrayValues(ArrayVal(entries))), nil
		}},
		"array_key_first": {1, func(args []Val, _ Env) (Val, error) {
			if entries, _ := entriesOf(args[0]); len(entries) > 0 {
				return keyToVal(entries[0].Key), nil
			}
			return NullVal(), nil
		}},
		"array_key_last": {1, func(args []Val, _ Env) (Val, error) {
			if entries, _ := entriesOf(args[0]); len(entries) > 0 {
				return keyToVal(entries[len(entries)-1].Key), nil
			}
			return NullVal(), nil
		}},
		"array_merge": {0, func(args []Val, _ Env) (Val, error) {
			var out []Entry
			var next int64
			for _, a := range args {
				entries, ok := entriesOf(a)
				if !ok {
					return NullVal(), NewError("array_merge(): arguments must be of type array")
				}
			entry:
				for _, e := range entries {
					if e.Key.IsInt {
						out = append(out, Entry{Key: IntKey(next), Val: e.Val})
						next++
						continue
					}
					for i := range out {
						if out[i].Key.Equal(e.Key) {
							out[i].Val = e.Val
							continue entry
						}
					}
					out = append(out, e)
				}
			}
			return ArrayVal(out), nil
		}},
		"array_flatten": {1, func(args []Val, _ Env) (Val, error) { return list(flatten(args[0], nil)), nil }},

		"json_encode": {1, func(args []Val, _ Env) (Val, error) {
			var flags int64
			if len(args) > 1 {
				flags = ToPHPInt(args[1])
			}
			var b strings.Builder
			if err := jsonEncode(&b, args[0], flags, 0); err != nil {
				return NullVal(), err
			}
			if flags&128 != 0 {
				var pretty bytes.Buffer
				if err := json.Indent(&pretty, []byte(b.String()), "", "    "); err != nil {
					return NullVal(), NewError("json_encode(): " + err.Error())
				}
				return StrVal(pretty.String()), nil
			}
			return StrVal(b.String()), nil
		}},
		"e": {1, func(args []Val, env Env) (Val, error) {
			if len(args) > 1 && !args[1].IsTruthy() {
				env.NoDoubleEncode = true
			}
			out, err := escapeValue(args[0], env)
			return StrVal(out), err
		}},
		"htmlspecialchars": onString(Escape),
		"addslashes":       onString(strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`, "\x00", `\0`).Replace),
		"basename": {1, func(args []Val, _ Env) (Val, error) {
			s, err := stringArgs(args, 2)
			if err != nil {
				return NullVal(), err
			}
			base := strings.TrimRight(s[0], "/")
			base = base[strings.LastIndexByte(base, '/')+1:]
			if s[1] != base {
				base = strings.TrimSuffix(base, s[1])
			}
			return StrVal(base), nil
		}},
		"function_exists": {1, func(args []Val, env Env) (Val, error) {
			name, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			_, registered := env.Functions[name]
			lower := strings.ToLower(name)
			_, builtIn := builtins[lower]
			return BoolVal(registered || builtIn || slices.Contains([]string{"_i", "__", "trans", "preg_replace"}, lower)), nil
		}},
		"time": {0, func(_ []Val, env Env) (Val, error) { return IntVal(env.Now.Time.Unix()), nil }},
		"strtotime": {1, func(args []Val, env Env) (Val, error) {
			text, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			if strings.EqualFold(text, "now") {
				return IntVal(env.Now.Time.Unix()), nil
			}
			d, err := ParseDate(text)
			if err != nil {
				return BoolVal(false), nil
			}
			return IntVal(d.Time.Unix()), nil
		}},
		"date": {1, func(args []Val, env Env) (Val, error) {
			format, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			when := env.Now
			if len(args) > 1 && !args[1].IsNull() {
				when.Time = timeFromUnix(ToPHPInt(args[1]))
			}
			out, err := when.Format(format)
			return StrVal(out), err
		}},
		"csrf_field": {0, func(_ []Val, env Env) (Val, error) {
			token, ok := env.Functions["csrf_token"]
			if !ok {
				return NullVal(), NewError("@csrf needs a csrf_token function in Env.Functions")
			}
			v, err := token(nil)
			if err != nil {
				return NullVal(), err
			}
			s, err := v.ToPHPString()
			return HTMLVal(`<input type="hidden" name="_token" value="` + s + `" autocomplete="off">`), err
		}},
		"method_field": {1, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			return HTMLVal(`<input type="hidden" name="_method" value="` + s + `">`), err
		}},
	}
}

// builtinStatics are keyed by the class name without its namespace.
var builtinStatics = map[string]builtin{
	"Carbon::now":   {0, func(_ []Val, env Env) (Val, error) { return DateVal(env.Now), nil }},
	"Carbon::parse": {0, parseCarbon},
	"View::hasSection": {1, func(args []Val, env Env) (Val, error) {
		name, err := args[0].ToPHPString()
		return BoolVal(env.state != nil && env.state.has(name)), err
	}},
	"Str::lower":    onString(strings.ToLower),
	"Str::upper":    onString(strings.ToUpper),
	"Str::ucfirst":  onString(upperFirst),
	"Str::contains": onStrings(2, func(s []string) Val { return BoolVal(s[1] != "" && strings.Contains(s[0], s[1])) }),
	"Str::startsWith": onStrings(2, func(s []string) Val {
		return BoolVal(s[1] != "" && strings.HasPrefix(s[0], s[1]))
	}),
	"Str::endsWith": onStrings(2, func(s []string) Val {
		return BoolVal(s[1] != "" && strings.HasSuffix(s[0], s[1]))
	}),
	"Str::after": onStrings(2, func(s []string) Val {
		if _, after, ok := strings.Cut(s[0], s[1]); ok && s[1] != "" {
			return StrVal(after)
		}
		return StrVal(s[0])
	}),
	"Str::before": onStrings(2, func(s []string) Val {
		if before, _, ok := strings.Cut(s[0], s[1]); ok && s[1] != "" {
			return StrVal(before)
		}
		return StrVal(s[0])
	}),
	"Str::limit": {1, func(args []Val, _ Env) (Val, error) {
		s, err := args[0].ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		limit, end := 100, "..."
		if len(args) > 1 {
			limit = max(int(ToPHPInt(args[1])), 0)
		}
		if len(args) > 2 {
			if end, err = args[2].ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		if r := []rune(s); len(r) > limit {
			s = strings.TrimRight(string(r[:limit]), " \t\n\r") + end
		}
		return StrVal(s), nil
	}},
	"Arr::flatten": {1, func(args []Val, _ Env) (Val, error) { return list(flatten(args[0], nil)), nil }},
}

// arrayMethod provides the Laravel collection methods that templates call on
// lists of data.
func arrayMethod(target Val, method string, args []Val) (Val, error) {
	entries := target.Array
	values := arrayValues(target)
	key := func(v Val, name Val) Val {
		k, err := KeyFromVal(name)
		if err != nil {
			return NullVal()
		}
		if v.Kind == KindObject {
			p, _ := v.Obj.Property(k.String())
			return p
		}
		item, _ := v.Get(k)
		return item
	}
	switch method {
	case "count":
		return IntVal(int64(len(entries))), nil
	case "isEmpty":
		return BoolVal(len(entries) == 0), nil
	case "isNotEmpty":
		return BoolVal(len(entries) > 0), nil
	case "all", "toArray":
		return target, nil
	case "first":
		if len(values) > 0 {
			return values[0], nil
		}
		return NullVal(), nil
	case "last":
		if len(values) > 0 {
			return values[len(values)-1], nil
		}
		return NullVal(), nil
	case "values":
		return list(values), nil
	case "keys":
		keys := make([]Val, len(entries))
		for i, e := range entries {
			keys[i] = keyToVal(e.Key)
		}
		return list(keys), nil
	}
	if len(args) >= 1 {
		switch method {
		case "has":
			k, err := KeyFromVal(args[0])
			if err != nil {
				return NullVal(), err
			}
			_, ok := target.Get(k)
			return BoolVal(ok), nil
		case "get":
			k, err := KeyFromVal(args[0])
			if err != nil {
				return NullVal(), err
			}
			if v, ok := target.Get(k); ok {
				return v, nil
			}
			if len(args) > 1 {
				return args[1], nil
			}
			return NullVal(), nil
		case "contains":
			for _, v := range values {
				if (len(args) == 1 && v.LooseEq(args[0])) || (len(args) == 2 && key(v, args[0]).LooseEq(args[1])) {
					return BoolVal(true), nil
				}
			}
			return BoolVal(false), nil
		case "pluck":
			out := make([]Val, len(values))
			for i, v := range values {
				out[i] = key(v, args[0])
			}
			return list(out), nil
		case "sortBy", "sortByDesc":
			sorted := slices.Clone(entries)
			sign := 1
			if method == "sortByDesc" {
				sign = -1
			}
			slices.SortStableFunc(sorted, func(a, b Entry) int {
				return sign * compareValues(key(a.Val, args[0]), key(b.Val, args[0]))
			})
			return ArrayVal(sorted), nil
		}
	}
	if method == "implode" {
		parts := make([]string, len(values))
		glue := ""
		var err error
		if len(args) > 0 {
			if glue, err = args[len(args)-1].ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		for i, v := range values {
			if len(args) == 2 {
				v = key(v, args[0])
			}
			if parts[i], err = v.ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		return StrVal(strings.Join(parts, glue)), nil
	}
	return NullVal(), NewError(fmt.Sprintf("Call to a member function %s() on array", method))
}
