package blade

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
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

// ---- case conversion, as Illuminate\Support\Str does it ----

func studly(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || unicode.IsSpace(r) })
	for i := range words {
		words[i] = upperFirst(words[i])
	}
	return strings.Join(words, "")
}

func camel(s string) string {
	out := studly(s)
	for i, r := range out {
		if i == 0 {
			return string(unicode.ToLower(r)) + out[len(string(r)):]
		}
	}
	return out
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
			pair{":" + upperFirst(key), upperFirst(value)},
			pair{":" + strings.ToUpper(key), strings.ToUpper(value)},
			pair{":" + key, value})
	}
	// strtr: the longest match wins and replaced text is not scanned again.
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
	if number != 1 {
		index = 1
	}
	if index >= len(parts) {
		index = 0
	}
	return strings.TrimSpace(parts[index])
}

func transChoice(args []Val, env Env) (Val, error) {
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

func jsEncode(v Val) (string, error) {
	var b strings.Builder
	err := jsonEncode(&b, v, jsFlags, 0)
	return b.String(), err
}

// jsFrom renders a value as a JavaScript expression, like Js::from.
func jsFrom(v Val) (Val, error) {
	quoted := func(s string) (string, error) {
		encoded, err := jsEncode(StrVal(s))
		if err != nil {
			return "", err
		}
		return "'" + encoded[1:len(encoded)-1] + "'", nil
	}
	if v.Kind == KindStr {
		out, err := quoted(v.Str)
		return HTMLVal(out), err
	}
	encoded, err := jsEncode(v)
	if err != nil {
		return NullVal(), err
	}
	if encoded == "[]" || encoded == "{}" || !strings.ContainsRune("\"{[", rune(encoded[0])) {
		return HTMLVal(encoded), nil
	}
	out, err := quoted(encoded)
	return HTMLVal("JSON.parse(" + out + ")"), err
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
	functions["optional"] = builtin{0, func(args []Val, _ Env) (Val, error) {
		if v := arg(args, 0); !v.IsNull() {
			return v, nil
		}
		return ObjectVal(nullObject{}), nil
	}}
	functions["value"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		if f, ok := callable(args[0]); ok {
			return f.Invoke(args[1:])
		}
		return args[0], nil
	}}
	functions["now"] = builtin{0, func(_ []Val, env Env) (Val, error) { return callStatic("Carbon", "now", nil, env) }}
	functions["today"] = builtin{0, func(_ []Val, env Env) (Val, error) {
		zone := time.FixedZone("", env.Now.Offset)
		year, month, day := env.Now.Time.In(zone).Date()
		return DateVal(Date{Time: time.Date(year, month, day, 0, 0, 0, 0, zone), Offset: env.Now.Offset}), nil
	}}
	functions["array_map"] = builtin{2, func(args []Val, env Env) (Val, error) {
		entries, err := callbackArray(args[1])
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
		callback := arg(args, 1)
		out, err := filterEntries(entries, func(v Val, _ Key) (bool, error) {
			if callback.IsNull() {
				return v.IsTruthy(), nil
			}
			result, err := invoke(callback, []Val{v}, env)
			return result.IsTruthy(), err
		})
		return ArrayVal(out), err
	}}
	functions["trans_choice"] = builtin{2, transChoice}

	statics["Js::from"] = builtin{1, func(args []Val, _ Env) (Val, error) { return jsFrom(args[0]) }}
	statics["Str::camel"] = onString(camel)
	statics["Str::studly"] = onString(studly)
	statics["Str::kebab"] = onString(func(s string) string { return snake(s, "-") })
	statics["Str::snake"] = onString(func(s string) string { return snake(s, "_") })
	statics["Str::title"] = onString(func(s string) string { return ucwords(strings.ToLower(s)) })
	statics["Arr::get"] = functions["data_get"]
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
