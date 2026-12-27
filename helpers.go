package blade

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// nullObject is what optional(null) returns: everything on it reads as null.
type nullObject struct{}

func (nullObject) Property(string) (Val, bool)     { return NullVal(), true }
func (nullObject) Call(string, []Val) (Val, error) { return NullVal(), nil }

func isBlank(v Val) bool {
	switch v.Kind {
	case KindNull:
		return true
	case KindStr:
		return strings.TrimSpace(v.Str) == ""
	case KindArray:
		return len(v.Array) == 0
	case KindObject:
		if it, ok := v.Obj.(Iterable); ok {
			return len(it.Entries()) == 0
		}
	}
	return false
}

// ---- strings, as Illuminate\Support\Str handles them ----

func mbUpperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// title is mb_convert_case(..., MB_CASE_TITLE).
func title(s string) string {
	inWord := false
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) {
			inWord = inWord && strings.ContainsRune("'.:\u2019\u00ad", r)
			return r
		}
		if inWord {
			return unicode.ToLower(r)
		}
		inWord = true
		return unicode.ToUpper(r)
	}, s)
}

// wide holds the ranges of characters that mb_strwidth() counts as two columns.
var wide = [][2]rune{
	{0x1100, 0x115F}, {0x231A, 0x231B}, {0x2329, 0x232A}, {0x23E9, 0x23EC}, {0x23F0, 0x23F0},
	{0x23F3, 0x23F3}, {0x25FD, 0x25FE}, {0x2614, 0x2615}, {0x2648, 0x2653}, {0x267F, 0x267F},
	{0x2693, 0x2693}, {0x26A1, 0x26A1}, {0x26AA, 0x26AB}, {0x26BD, 0x26BE}, {0x26C4, 0x26C5},
	{0x26CE, 0x26CE}, {0x26D4, 0x26D4}, {0x26EA, 0x26EA}, {0x26F2, 0x26F3}, {0x26F5, 0x26F5},
	{0x26FA, 0x26FA}, {0x26FD, 0x26FD}, {0x2705, 0x2705}, {0x270A, 0x270B}, {0x2728, 0x2728},
	{0x274C, 0x274C}, {0x274E, 0x274E}, {0x2753, 0x2755}, {0x2757, 0x2757}, {0x2795, 0x2797},
	{0x27B0, 0x27B0}, {0x27BF, 0x27BF}, {0x2B1B, 0x2B1C}, {0x2B50, 0x2B50}, {0x2B55, 0x2B55},
	{0x2E80, 0x303E}, {0x3041, 0xA4CF}, {0xA960, 0xA97F}, {0xAC00, 0xD7A3}, {0xF900, 0xFAFF},
	{0xFE10, 0xFE19}, {0xFE30, 0xFE6F}, {0xFF00, 0xFF60}, {0xFFE0, 0xFFE6}, {0x16FE0, 0x18CFF},
	{0x1B000, 0x1B2FF}, {0x1F004, 0x1F004}, {0x1F0CF, 0x1F0CF}, {0x1F18E, 0x1F18E}, {0x1F191, 0x1F19A},
	{0x1F200, 0x1F320}, {0x1F32D, 0x1F335}, {0x1F337, 0x1F37C}, {0x1F37E, 0x1F393}, {0x1F3A0, 0x1F3CA},
	{0x1F3CF, 0x1F3D3}, {0x1F3E0, 0x1F3F0}, {0x1F3F4, 0x1F3F4}, {0x1F3F8, 0x1F43E}, {0x1F440, 0x1F440},
	{0x1F442, 0x1F4FC}, {0x1F4FF, 0x1F53D}, {0x1F54B, 0x1F54E}, {0x1F550, 0x1F567}, {0x1F57A, 0x1F57A},
	{0x1F595, 0x1F596}, {0x1F5A4, 0x1F5A4}, {0x1F5FB, 0x1F64F}, {0x1F680, 0x1F6C5}, {0x1F6CC, 0x1F6CC},
	{0x1F6D0, 0x1F6D2}, {0x1F6D5, 0x1F6D7}, {0x1F6DC, 0x1F6DF}, {0x1F6EB, 0x1F6EC}, {0x1F6F4, 0x1F6FC},
	{0x1F7E0, 0x1F7EB}, {0x1F7F0, 0x1F7F0}, {0x1F90C, 0x1F93A}, {0x1F93C, 0x1F945}, {0x1F947, 0x1F9FF},
	{0x1FA70, 0x1FAFF}, {0x20000, 0x3FFFD},
}

func columns(r rune) int {
	if r >= wide[0][0] && slices.ContainsFunc(wide, func(w [2]rune) bool { return w[0] <= r && r <= w[1] }) {
		return 2
	}
	return 1
}

func studly(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || unicode.IsSpace(r) })
	for i := range words {
		words[i] = mbUpperFirst(words[i])
	}
	return strings.Join(words, "")
}

func camel(s string) string {
	out := studly(s)
	if out == "" {
		return ""
	}
	r, n := utf8.DecodeRuneInString(out)
	return string(unicode.ToLower(r)) + out[n:]
}

func snake(s, delimiter string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsLower(r) }) {
		return s
	}
	words := strings.Fields(s)
	for i := 1; i < len(words); i++ {
		words[i] = upperFirst(words[i])
	}
	if len(words) > 0 {
		words[0] = upperFirst(words[0])
	}
	var b strings.Builder
	for i, r := range []rune(strings.Join(words, "")) {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteString(delimiter)
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// ---- translation ----

// replacePlaceholders fills :name, :Name and :NAME as Laravel's translator does.
func replacePlaceholders(line string, replacements []Entry) (string, error) {
	type pair struct{ from, to string }
	var pairs []pair
	for _, e := range replacements {
		key := e.Key.String()
		value, err := e.Val.ToPHPString()
		if err != nil {
			return "", err
		}
		pairs = append(pairs,
			pair{":" + mbUpperFirst(key), mbUpperFirst(value)},
			pair{":" + strings.ToUpper(key), strings.ToUpper(value)},
			pair{":" + key, value})
	}
	// strtr: the longest match wins, or else the last pair, and replaced text is
	// not scanned again.
	slices.Reverse(pairs)
	slices.SortStableFunc(pairs, func(a, b pair) int { return len(b.from) - len(a.from) })
	var oldNew []string
	for _, p := range pairs {
		oldNew = append(oldNew, p.from, p.to)
	}
	return strings.NewReplacer(oldNew...).Replace(line), nil
}

func isList(entries []Entry) bool {
	return !slices.ContainsFunc(entries, func(e Entry) bool { return !e.Key.IsInt })
}

// matchCondition reads the `{n}` or `[from,to]` that starts a plural form.
func matchCondition(part string, number float64) (text string, conditional, matched bool) {
	trimmed := strings.TrimLeft(part, " \t\r\n")
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return part, false, false
	}
	end := strings.IndexAny(trimmed, "}]")
	if end < 0 {
		return part, false, false
	}
	condition, text := trimmed[1:end], trimmed[end+1:]
	bound := func(s string, open float64) float64 {
		s = strings.TrimSpace(s)
		if s == "*" {
			return open
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.NaN()
		}
		return f
	}
	from, to, isRange := strings.Cut(condition, ",")
	if isRange {
		return text, true, number >= bound(from, math.Inf(-1)) && number <= bound(to, math.Inf(1))
	}
	return text, true, bound(condition, math.NaN()) == number
}

// choosePlural picks the form of "one|many" or "{0} none|[1,*] some" for a
// number, with the English rule for forms without conditions.
func choosePlural(line string, number float64) string {
	parts := strings.Split(line, "|")
	for i, part := range parts {
		text, conditional, matched := matchCondition(part, number)
		if matched {
			return strings.TrimSpace(text)
		}
		if conditional {
			parts[i] = text
		}
	}
	index := 0
	if math.Abs(number) != 1 {
		index = 1
	}
	if index >= len(parts) {
		index = 0
	}
	return strings.TrimSpace(parts[index])
}

// sameLocale reports a locale that Env.Translate may not be for: it does not say
// which one it has, so that is taken to be Laravel's default, "en".
func sameLocale(function string, argument int, locale Val, env Env) error {
	if env.Translate == nil || locale.IsNull() || locale.LooseEq(StrVal("en")) {
		return nil
	}
	return notSupported(function, argument)
}

func transChoice(args []Val, env Env) (Val, error) {
	if err := sameLocale("trans_choice", 4, arg(args, 3), env); err != nil {
		return NullVal(), err
	}
	line, err := translate(env, args[0])
	if err != nil {
		return NullVal(), err
	}
	count := args[1]
	if entries, ok := entriesOf(count); ok {
		count = IntVal(int64(len(entries)))
	}
	replacements := []Entry{}
	if more, ok := entriesOf(arg(args, 2)); ok {
		replacements = append(replacements, more...)
	}
	if _, ok := ArrayVal(replacements).Get(StrKey("count")); !ok {
		replacements = append(replacements, Entry{Key: StrKey("count"), Val: count})
	}
	n, err := toNumber(count)
	if err != nil {
		return NullVal(), err
	}
	number := n.Float
	if n.Kind == KindInt {
		number = float64(n.Int)
	}
	text, err := replacePlaceholders(choosePlural(line.Str, number), replacements)
	return StrVal(text), err
}

// ---- Illuminate\Support\Js ----

const jsFlags = 1 | 2 | 4 | 8 // JSON_HEX_TAG | AMP | APOS | QUOT

func jsEncode(v Val, flags int64) (string, error) {
	var b strings.Builder
	err := jsonEncode(&b, v, jsFlags|flags, 0)
	if err != nil || flags&128 == 0 { // JSON_PRETTY_PRINT
		return b.String(), err
	}
	return jsonPretty(b.String())
}

// jsFrom renders a value as a JavaScript expression, like Js::from.
func jsFrom(v Val, flags int64) (Val, error) {
	quoted := func(s string) (string, error) {
		encoded, err := jsEncode(StrVal(s), flags)
		if err != nil {
			return "", err
		}
		return "'" + encoded[1:len(encoded)-1] + "'", nil
	}
	if v.Kind == KindStr {
		out, err := quoted(v.Str)
		return HTMLVal(out), err
	}
	encoded, err := jsEncode(v, flags)
	if err != nil {
		return NullVal(), err
	}
	if encoded == "[]" || encoded == "{}" || !strings.ContainsRune("\"{[", rune(encoded[0])) {
		return HTMLVal(encoded), nil
	}
	out, err := quoted(encoded)
	return HTMLVal("JSON.parse(" + out + ")"), err
}

// mapArrays is array_map with several arrays: a list, with null where one is shorter.
func mapArrays(callback Val, arrays []Val, env Env) (Val, error) {
	longest := 0
	for _, array := range arrays {
		entries, err := callbackArray(array)
		if err != nil {
			return NullVal(), err
		}
		longest = max(longest, len(entries))
	}
	out := make([]Val, longest)
	for i := range out {
		given := make([]Val, len(arrays))
		for j, array := range arrays {
			if entries, _ := callbackArray(array); i < len(entries) {
				given[j] = entries[i].Val
			}
		}
		if out[i] = list(given); !callback.IsNull() {
			var err error
			if out[i], err = invoke(callback, given, env); err != nil {
				return NullVal(), err
			}
		}
	}
	return list(out), nil
}

func callbackArray(v Val) ([]Entry, error) {
	entries, ok := entriesOf(v)
	if !ok {
		return nil, NewError("An array is needed")
	}
	return entries, nil
}

func addHelpers(functions, statics map[string]builtin) {
	functions["collect"] = builtin{0, func(args []Val, _ Env) (Val, error) {
		v := arg(args, 0)
		if entries, ok := entriesOf(v); ok {
			return ArrayVal(entries), nil
		}
		if v.IsNull() {
			return list(nil), nil
		}
		return list([]Val{v}), nil
	}}
	functions["data_get"] = builtin{2, func(args []Val, _ Env) (Val, error) {
		if args[1].IsNull() {
			return args[0], nil
		}
		path, err := args[1].ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		if v, ok := dataGet(args[0], path); ok {
			return v, nil
		}
		return arg(args, 2), nil
	}}
	functions["blank"] = builtin{1, func(args []Val, _ Env) (Val, error) { return BoolVal(isBlank(args[0])), nil }}
	functions["filled"] = builtin{1, func(args []Val, _ Env) (Val, error) { return BoolVal(!isBlank(args[0])), nil }}
	functions["optional"] = builtin{0, func(args []Val, env Env) (Val, error) {
		if v := arg(args, 0); !v.IsNull() {
			if callback := arg(args, 1); !callback.IsNull() {
				return invoke(callback, args[:1], env)
			}
			return v, nil
		}
		if !arg(args, 1).IsNull() {
			return NullVal(), nil
		}
		return ObjectVal(nullObject{}), nil
	}}
	functions["value"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		if f, ok := callable(args[0]); ok {
			return f.Invoke(args[1:])
		}
		return args[0], nil
	}}
	functions["now"] = builtin{0, func(args []Val, env Env) (Val, error) { return callStatic("Carbon", "now", args, env) }}
	functions["today"] = builtin{0, func(args []Val, env Env) (Val, error) {
		now, err := nowIn(args, env)
		zone := time.FixedZone("", now.Offset)
		year, month, day := now.Time.In(zone).Date()
		return DateVal(Date{Time: time.Date(year, month, day, 0, 0, 0, 0, zone), Offset: now.Offset}), err
	}}
	functions["array_map"] = builtin{2, func(args []Val, env Env) (Val, error) {
		entries, err := callbackArray(args[1])
		if len(args) > 2 {
			return mapArrays(args[0], args[1:], env)
		}
		if err != nil || args[0].IsNull() {
			return args[1], err
		}
		out := slices.Clone(entries)
		for i := range out {
			if out[i].Val, err = invoke(args[0], []Val{out[i].Val}, env); err != nil {
				return NullVal(), err
			}
		}
		return ArrayVal(out), nil
	}}
	functions["array_filter"] = builtin{1, func(args []Val, env Env) (Val, error) {
		entries, err := callbackArray(args[0])
		if err != nil {
			return NullVal(), err
		}
		callback, mode := arg(args, 1), ToPHPInt(arg(args, 2))
		out, err := filterEntries(entries, func(v Val, k Key) (bool, error) {
			if callback.IsNull() {
				return v.IsTruthy(), nil
			}
			given := []Val{v}
			switch mode {
			case 1: // ARRAY_FILTER_USE_BOTH
				given = []Val{v, keyToVal(k)}
			case 2: // ARRAY_FILTER_USE_KEY
				given = []Val{keyToVal(k)}
			}
			result, err := invoke(callback, given, env)
			return result.IsTruthy(), err
		})
		return ArrayVal(out), err
	}}
	functions["trans_choice"] = builtin{2, transChoice}

	statics["Js::from"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		flags := ToPHPInt(arg(args, 1))
		if !arg(args, 2).IsNull() && int64(args[0].nested) > ToPHPInt(args[2]) {
			return NullVal(), NewError("Js::from(): maximum stack depth exceeded")
		}
		return jsFrom(args[0], flags)
	}}
	statics["Str::camel"] = onString(camel)
	statics["Str::studly"] = onString(studly)
	statics["Str::kebab"] = onString(func(s string) string { return snake(s, "-") })
	statics["Str::snake"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		s, err := stringArgs(args, 2)
		if err != nil {
			return NullVal(), err
		}
		if len(args) < 2 {
			s[1] = "_"
		}
		return StrVal(snake(s[0], s[1])), nil
	}}
	statics["Str::title"] = onString(title)
	statics["Arr::get"] = builtin{2, func(args []Val, _ Env) (Val, error) {
		if args[1].IsNull() {
			return args[0], nil
		}
		path, err := args[1].ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		v, ok := args[0].Get(KeyFromName(path))
		if ok {
			return v, nil
		}
		v = args[0]
		for _, segment := range strings.Split(path, ".") {
			if v, ok, _ = property(v, segment); !ok {
				return arg(args, 2), nil
			}
		}
		return v, nil
	}}
	statics["Arr::wrap"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		switch args[0].Kind {
		case KindArray:
			return args[0], nil
		case KindNull:
			return list(nil), nil
		}
		return list(args), nil
	}}
}
