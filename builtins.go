package blade

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

// flatten appends the values of v to out, down to a depth; 0 has no limit.
func flatten(v Val, depth int64, out []Val) []Val {
	entries, ok := entriesOf(v)
	if !ok {
		return append(out, v)
	}
	for _, e := range entries {
		if _, nested := entriesOf(e.Val); nested && depth != 1 {
			out = flatten(e.Val, depth-1, out)
		} else if nested {
			out = append(out, arrayValues(e.Val)...)
		} else {
			out = append(out, e.Val)
		}
	}
	return out
}

// countAll counts like COUNT_RECURSIVE.
func countAll(entries []Entry) int {
	n := len(entries)
	for _, e := range entries {
		n += countAll(e.Val.Array)
	}
	return n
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
			cut = characterRanges(s[1])
		}
		return StrVal(f(s[0], cut)), nil
	}}
}

// textToInt is intval($text, $base): the number that text starts with.
func textToInt(text string, base int64) int64 {
	digits := strings.TrimLeft(text, " \t\n\r\v\f")
	sign := ""
	if digits != "" && (digits[0] == '-' || digits[0] == '+') {
		sign, digits = digits[:1], digits[1:]
	}
	prefix := strings.ToLower(digits[:min(len(digits), 2)])
	bases := map[string]int64{"0x": 16, "0b": 2}
	if implied := bases[prefix]; implied != 0 && (base == 0 || base == implied) {
		base, digits = implied, digits[2:]
	} else if base == 0 && strings.HasPrefix(digits, "0") {
		base = 8
	} else if base == 0 {
		base = 10
	}
	if base < 2 || base > 36 {
		return 0
	}
	end := 0
	for end < len(digits) {
		if _, err := strconv.ParseInt(digits[end:end+1], int(base), 64); err != nil {
			break
		}
		end++
	}
	n, _ := strconv.ParseInt(sign+digits[:end], int(base), 64) // the nearest limit if it is too large
	return n
}

// byteRange is the part of text that an offset and a length select.
func byteRange(text string, offset, length Val) (start, end int, ok bool) {
	size := int64(len(text))
	from, count := ToPHPInt(offset), ToPHPInt(length)
	if from < 0 {
		from += size
	}
	if from < 0 || from > size {
		return 0, 0, false
	}
	if length.IsNull() {
		count = size - from
	} else if count < 0 {
		count += size - from
	}
	return int(from), int(from + count), count >= 0 && count <= size-from
}

// equal is == or ===.
func equal(a, b, strict Val) bool {
	if strict.IsTruthy() {
		return a.StrictEq(b)
	}
	return a.LooseEq(b)
}

var (
	lineBreaks = regexp.MustCompile(`[\n\r]+`)
	lastWord   = regexp.MustCompile(`(.*)\s.*`)
)

// stripTags is PHP's strip_tags; ok is false for a comment, PHP or a tag in a tag.
func stripTags(text string) (stripped string, ok bool) {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '<' || (i+1 < len(text) && strings.IndexByte(" \t\n\r\v\f", text[i+1]) >= 0) {
			out.WriteByte(text[i])
			continue
		}
		quote := byte(0)
		for i++; i < len(text) && (text[i] != '>' || quote != 0); i++ {
			switch c := text[i]; {
			case c == quote:
				quote = 0
			case quote == 0 && (c == '"' || c == '\''):
				quote = c
			case c == '<' || (text[i-1] == '<' && (c == '!' || c == '?')):
				return "", false
			}
		}
	}
	return out.String(), true
}

// widthLimit is rtrim(mb_strimwidth($text, 0, $limit)); cut reports a longer text.
func widthLimit(text string, limit int) (short string, cut bool) {
	used, end := 0, len(text)
	for i, r := range text {
		if used += columns(r); used > limit {
			end = min(end, i)
		}
	}
	return strings.TrimRight(text[:end], " \t\n\r\x00\x0b"), used > limit
}

// characterRanges spells out the `a..z` in what trim() removes.
func characterRanges(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i+3 < len(s) && s[i+1:i+3] == ".." && s[i] <= s[i+3] && s[i+3] < utf8.RuneSelf {
			for c := s[i]; c < s[i+3]; c++ {
				b.WriteByte(c)
			}
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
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

// PHP's own string functions know ASCII only, unlike mb_* and Str.

func asciiLower(s string) string {
	return mapBytes(s, func(c byte) bool { return c >= 'A' && c <= 'Z' })
}

func asciiUpper(s string) string {
	return mapBytes(s, func(c byte) bool { return c >= 'a' && c <= 'z' })
}

// mapBytes changes the case of the letters for which change is true.
func mapBytes(s string, change func(byte) bool) string {
	b := []byte(s)
	for i, c := range b {
		if change(c) {
			b[i] = c ^ 0x20
		}
	}
	return string(b)
}

func upperFirst(s string) string {
	n := min(len(s), 1)
	return asciiUpper(s[:n]) + s[n:]
}

func ucwords(s, separators string) string {
	b := []byte(s)
	start := true
	for i, c := range b {
		if start && c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
		start = strings.IndexByte(separators, c) >= 0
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
			end = start + min(n, len(s)-start)
		}
	}
	return s[start:end]
}

// roundPlaces is PHP 8.4's round().
// mode is one of PHP's PHP_ROUND_HALF_UP (1), _DOWN, _EVEN and _ODD (4).
func roundPlaces(x float64, places int, mode int64) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	places = min(max(places, -400), 400)
	scale := math.Pow(10, math.Abs(float64(places)))
	scaled, unscale := x*scale, func(n float64) float64 { return n / scale }
	if places < 0 {
		scaled, unscale = x/scale, func(n float64) float64 { return n * scale }
	}
	if math.Abs(scaled) >= 1e16 {
		return x
	}
	// Comparing with the unscaled edge hides binary noise: 1.005 rounds to 1.01.
	rounded := math.Trunc(scaled)
	size, half := math.Abs(x), math.Abs(unscale(rounded+math.Copysign(0.5, scaled)))
	odd := math.Mod(rounded, 2) != 0
	if size > half || size == half && (mode == 1 || mode == 3 && odd || mode == 4 && !odd) {
		rounded += math.Copysign(1, scaled)
	}
	if rounded == 0 { // the scale can be infinite
		return rounded
	}
	return unscale(rounded)
}

func numberFormat(args []Val) (Val, error) {
	n, err := toNumber(args[0])
	if err != nil {
		return NullVal(), err
	}
	x, _ := n.asFloat64()
	places, point, separator := 0, ".", ","
	if len(args) > 1 {
		places = int(ToPHPInt(args[1]))
	}
	decimals := max(places, 0)
	if decimals > 500 {
		return NullVal(), NewError("number_format() with this many decimals is not supported")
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
	rounded := roundPlaces(x, places, 1)
	if math.IsInf(rounded, 0) || math.IsNaN(rounded) {
		return StrVal(strings.ToLower(phpFloat(rounded))), nil
	}
	text := strconv.FormatFloat(math.Abs(rounded), 'f', decimals, 64)
	if n.Kind == KindInt && places >= 0 { // a float does not hold every integer
		text = strconv.FormatUint(magnitude(n.Int), 10) + "." + strings.Repeat("0", decimals)
	}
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
	const maxWidth = 1 << 20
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
				n = min(n*10+int(format[i]-'0'), maxWidth+1)
				i++
			}
			return n
		}
		width, precision := number(), -1
		if i < len(format) && format[i] == '.' {
			i++
			precision = number()
		}
		if width > maxWidth || precision > maxWidth {
			return "", NewError("A number in the format of sprintf() is too large")
		}
		if i < len(format) && format[i] == 'l' {
			i++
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
		case 'd', 'i':
			text = strconv.FormatInt(ToPHPInt(arg), 10)
		case 'u':
			text = strconv.FormatUint(uint64(ToPHPInt(arg)), 10)
		case 'f', 'F', 'e', 'E':
			f, err := castValue(CastFloat, arg)
			if err != nil {
				return "", err
			}
			if precision < 0 {
				precision = 6
			}
			if precision > 53 {
				return "", NewError("sprintf() supports at most 53 digits")
			}
			if f.Float == 0 {
				f.Float = 0 // PHP prints no sign for -0
			}
			switch x := f.Float; {
			case math.IsInf(x, 0) || math.IsNaN(x):
				text = phpFloat(x)
			case verb == 'f' || verb == 'F':
				text = strconv.FormatFloat(x, 'f', precision, 64)
			default: // the exponent has no leading zero in PHP
				text = strconv.FormatFloat(x, verb, precision, 64)
				if zero := len(text) - 2; text[zero] == '0' {
					text = text[:zero] + text[zero+1:]
				}
			}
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
		signed := strings.IndexByte("difFeE", format[i]) >= 0
		if plus && signed && !strings.HasPrefix(text, "-") {
			text = "+" + text
		}
		if fill := width - len(text); fill > 0 {
			switch {
			case left:
				if pad == '0' && strings.IndexByte("diu", format[i]) >= 0 {
					pad = ' ' // zeros would change the integer
				}
				text += strings.Repeat(string([]byte{pad}), fill)
			case signed && pad == '0' && (strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+")):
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
		if math.IsInf(v.Float, 0) || math.IsNaN(v.Float) {
			return NewError("json_encode(): Inf and NaN cannot be JSON encoded")
		}
		b.WriteString(floatText(strconv.FormatFloat(v.Float, 'e', -1, 64), 17, "e"))
	case KindStr:
		jsonString(b, v.Str, flags)
	case KindDate:
		jsonString(b, v.Date.Time.UTC().Format("2006-01-02T15:04:05.000000Z"), flags)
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

func jsonPretty(text string) (string, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(text), "", "    "); err != nil {
		return "", NewError("json_encode(): " + err.Error())
	}
	return out.String(), nil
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

var lineBreak = regexp.MustCompile(`\r\n|\n\r|\n|\r`)

var builtins map[string]builtin

// notSupported reports an argument that would change the result here: ignoring it
// would print something wrong.
func notSupported(function string, argument int) error {
	return NewError(fmt.Sprintf("%s(): argument %d is not supported", function, argument))
}

func init() {
	count := builtin{1, func(args []Val, _ Env) (Val, error) {
		entries, ok := entriesOf(args[0])
		if !ok {
			return NullVal(), NewError("count(): Argument #1 ($value) must be of type Countable|array")
		}
		if arg(args, 1).IsTruthy() {
			return IntVal(int64(countAll(entries))), nil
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
		entries, ok := entriesOf(pieces)
		if !ok {
			return NullVal(), NewError("implode(): an argument must be of type array")
		}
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

		"strtolower":    onString(asciiLower),
		"strtoupper":    onString(asciiUpper),
		"mb_strtolower": onString(strings.ToLower),
		"mb_strtoupper": onString(strings.ToUpper),
		"ucfirst":       onString(upperFirst),
		"lcfirst": onString(func(s string) string {
			n := min(len(s), 1)
			return asciiLower(s[:n]) + s[n:]
		}),
		"ucwords": {1, func(args []Val, _ Env) (Val, error) {
			s, err := stringArgs(args, 2)
			if err != nil {
				return NullVal(), err
			}
			if len(args) < 2 {
				s[1] = " \t\r\n\f\v"
			}
			return StrVal(ucwords(s[0], s[1])), nil
		}},
		"urlencode":     onString(func(s string) string { return urlEncode(s, false) }),
		"rawurlencode":  onString(func(s string) string { return urlEncode(s, true) }),
		"base64_encode": onString(func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }),
		"nl2br": {1, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			tag := "<br />"
			if len(args) > 1 && !args[1].IsTruthy() {
				tag = "<br>"
			}
			return StrVal(lineBreak.ReplaceAllString(s, tag+"$0")), err
		}},
		"trim":  trimmer(strings.Trim),
		"ltrim": trimmer(strings.TrimLeft),
		"rtrim": trimmer(strings.TrimRight),

		"strlen":    onStrings(1, func(s []string) Val { return IntVal(int64(len(s[0]))) }),
		"mb_strlen": onStrings(1, func(s []string) Val { return IntVal(int64(utf8.RuneCountInString(s[0]))) }),
		"strpos": {2, func(args []Val, _ Env) (Val, error) {
			s, err := stringArgs(args, 2)
			if err != nil {
				return NullVal(), err
			}
			start, _, ok := byteRange(s[0], arg(args, 2), NullVal())
			if !ok {
				return NullVal(), NewError("strpos(): Argument #3 ($offset) must be contained in argument #1 ($haystack)")
			}
			if i := strings.Index(s[0][start:], s[1]); i >= 0 {
				return IntVal(int64(start + i)), nil
			}
			return BoolVal(false), nil
		}},
		"substr_count": {2, func(args []Val, _ Env) (Val, error) {
			s, err := stringArgs(args, 2)
			if err != nil || s[1] == "" {
				return IntVal(0), err
			}
			start, end, ok := byteRange(s[0], arg(args, 2), arg(args, 3))
			if !ok {
				return NullVal(), NewError("substr_count(): the offset or length must be contained in argument #1 ($haystack)")
			}
			return IntVal(int64(strings.Count(s[0][start:end], s[1]))), nil
		}},
		"str_contains":    onStrings(2, func(s []string) Val { return BoolVal(strings.Contains(s[0], s[1])) }),
		"str_starts_with": onStrings(2, func(s []string) Val { return BoolVal(strings.HasPrefix(s[0], s[1])) }),
		"str_ends_with":   onStrings(2, func(s []string) Val { return BoolVal(strings.HasSuffix(s[0], s[1])) }),
		"str_repeat": {2, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			n := ToPHPInt(args[1])
			if err != nil || n < 0 || (s != "" && n > int64(1<<24/len(s))) {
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
			if len(args) > 3 { // a variable that receives the count
				return NullVal(), notSupported("str_replace", 4)
			}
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
			parts := strings.Split(s[1], s[0])
			if len(args) > 2 {
				switch limit := ToPHPInt(args[2]); {
				case limit < 0:
					parts = parts[:max(int64(len(parts))+limit, 0)]
				case limit < int64(len(parts)):
					parts = strings.SplitN(s[1], s[0], int(max(limit, 1)))
				}
			}
			return listOfStrings(parts), nil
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
			mode := int64(1)
			if len(args) > 2 {
				if mode = ToPHPInt(args[2]); mode < 1 || mode > 4 {
					return NullVal(), notSupported("round", 3)
				}
			}
			return FloatVal(roundPlaces(x, places, mode)), nil
		}},
		"floor": rounder(math.Floor),
		"ceil":  rounder(math.Ceil),
		"abs": {1, func(args []Val, _ Env) (Val, error) {
			n, err := toNumber(args[0])
			if err != nil {
				return NullVal(), err
			}
			if n.Kind == KindInt && n.Int < 0 {
				return arithmetic("*", n, IntVal(-1))
			}
			if n.Kind == KindInt {
				return n, nil
			}
			return FloatVal(math.Abs(n.Float)), nil
		}},
		"intval": {1, func(args []Val, _ Env) (Val, error) {
			if len(args) > 1 && args[0].Kind == KindStr && ToPHPInt(args[1]) != 10 {
				return IntVal(textToInt(args[0].Str, ToPHPInt(args[1]))), nil
			}
			return IntVal(ToPHPInt(args[0])), nil
		}},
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
			entries, err := callbackArray(args[0])
			if err != nil {
				return NullVal(), err
			}
			keys := make([]Val, 0, len(entries))
			for _, e := range entries {
				if len(args) < 2 || equal(e.Val, args[1], arg(args, 2)) {
					keys = append(keys, keyToVal(e.Key))
				}
			}
			return list(keys), nil
		}},
		"array_values": {1, func(args []Val, _ Env) (Val, error) {
			entries, err := callbackArray(args[0])
			if err != nil {
				return NullVal(), err
			}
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
		"array_flatten": {1, func(args []Val, _ Env) (Val, error) { return list(flatten(args[0], ToPHPInt(arg(args, 1)), nil)), nil }},

		"json_encode": {1, func(args []Val, _ Env) (Val, error) {
			var flags int64
			if len(args) > 1 {
				flags = ToPHPInt(args[1])
			}
			if !arg(args, 2).IsNull() && int64(args[0].nested) > ToPHPInt(args[2]) {
				return NullVal(), NewError("json_encode(): maximum stack depth exceeded")
			}
			var b strings.Builder
			if err := jsonEncode(&b, args[0], flags, 0); err != nil {
				return NullVal(), err
			}
			if flags&128 != 0 {
				pretty, err := jsonPretty(b.String())
				return StrVal(pretty), err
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
		"htmlspecialchars": {1, func(args []Val, _ Env) (Val, error) {
			s, err := args[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			flags := int64(3)
			if len(args) > 1 {
				flags = ToPHPInt(args[1])
			}
			double, single, apostrophe := flags&2 != 0, flags&1 != 0, "&#039;"
			if document := flags & 48; document == 16 || document == 48 { // ENT_XML1, ENT_HTML5
				apostrophe = "&apos;"
			}
			if len(args) > 3 && !args[3].IsTruthy() {
				if strings.ContainsAny(s, `'"`) && !(double && single && apostrophe == "&#039;") {
					return NullVal(), NewError("htmlspecialchars(): these flags are not supported")
				}
				return StrVal(EscapeOnce(s)), nil
			}
			s = Escape(s)
			if !single {
				apostrophe = "'"
			}
			s = strings.ReplaceAll(s, "&#039;", apostrophe)
			if !double {
				s = strings.ReplaceAll(s, "&quot;", `"`)
			}
			return StrVal(s), nil
		}},
		"addslashes": onString(strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`, "\x00", `\0`).Replace),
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
			if strings.EqualFold(strings.TrimSpace(text), "now") {
				if base := arg(args, 1); !base.IsNull() {
					return IntVal(ToPHPInt(base)), nil
				}
				return IntVal(env.Now.Time.Unix()), nil
			}
			d, err := ParseDate(text)
			// false would print 1970 for a format that only PHP reads.
			if err != nil && !phpReadsDate(text) {
				return BoolVal(false), nil
			}
			return IntVal(d.Time.Unix()), err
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
			env.NoDoubleEncode = true
			s, err := escapeValue(v, env)
			return HTMLVal(`<input type="hidden" name="_token" value="` + s + `" autocomplete="off">`), err
		}},
		"method_field": {1, func(args []Val, env Env) (Val, error) {
			env.NoDoubleEncode = true
			s, err := escapeValue(args[0], env)
			return HTMLVal(`<input type="hidden" name="_method" value="` + s + `">`), err
		}},
	}
	addHelpers(builtins, builtinStatics)
	addDirectiveHelpers(builtins, builtinStatics)
}

// builtinStatics are keyed by the class name without its namespace.
var builtinStatics = map[string]builtin{
	"Carbon::now": {0, func(args []Val, env Env) (Val, error) {
		now, err := nowIn(args, env)
		return DateVal(now), err
	}},
	"Carbon::parse": {0, parseCarbon},
	"View::hasSection": {1, func(args []Val, env Env) (Val, error) {
		name, err := args[0].ToPHPString()
		return BoolVal(env.state != nil && env.state.has(name)), err
	}},
	"Str::lower":   onString(strings.ToLower),
	"Str::upper":   onString(strings.ToUpper),
	"Str::ucfirst": onString(mbUpperFirst),
	"Str::contains": {2, func(args []Val, _ Env) (Val, error) {
		s, err := stringArgs(args, 2)
		if err == nil && arg(args, 2).IsTruthy() {
			s[0], s[1] = strings.ToLower(s[0]), strings.ToLower(s[1])
		}
		return BoolVal(err == nil && s[1] != "" && strings.Contains(s[0], s[1])), err
	}},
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
			if limit = int(ToPHPInt(args[1])); limit < 0 {
				return NullVal(), NewError("Str::limit() needs a positive limit")
			}
		}
		if len(args) > 2 {
			if end, err = args[2].ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		short, cut := widthLimit(s, limit)
		if !cut {
			return StrVal(s), nil
		}
		if arg(args, 3).IsTruthy() { // $preserveWords
			stripped, ok := stripTags(s)
			if !ok {
				return NullVal(), notSupported("Str::limit", 4)
			}
			text := []rune(phpTrim(lineBreaks.ReplaceAllString(stripped, " ")))
			short, _ = widthLimit(string(text), limit)
			if limit >= len(text) || text[limit] != ' ' {
				short = lastWord.ReplaceAllString(short, "$1")
			}
		}
		return StrVal(short + end), nil
	}},
	"Arr::flatten": {1, func(args []Val, _ Env) (Val, error) { return list(flatten(args[0], ToPHPInt(arg(args, 1)), nil)), nil }},
}
