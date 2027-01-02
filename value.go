package blade

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// Kind identifies the PHP runtime type stored inside Val.
type Kind uint8

const (
	KindNull Kind = iota
	KindBool
	KindInt
	KindFloat
	KindStr
	KindArray
	KindDate
	KindObject
)

// Key is a PHP array key: either an integer or a string.
type Key struct {
	IsInt bool
	Int   int64
	Str   string
}

// IntKey constructs an integer PHP array key.
func IntKey(v int64) Key { return Key{IsInt: true, Int: v} }

// StrKey constructs a string PHP array key.
func StrKey(v string) Key { return Key{IsInt: false, Str: v} }

// KeyFromName mirrors PHP turning a canonical integer string such as "12" into integer key 12.
func KeyFromName(name string) Key {
	if n, err := strconv.ParseInt(name, 10, 64); err == nil && strconv.FormatInt(n, 10) == name {
		return IntKey(n)
	}
	return StrKey(name)
}

// KeyFromVal converts a PHP value to an array offset key.
func KeyFromVal(v Val) (Key, error) {
	switch v.Kind {
	case KindInt:
		return IntKey(v.Int), nil
	case KindStr:
		return KeyFromName(v.Str), nil
	case KindBool:
		if v.Bool {
			return IntKey(1), nil
		}
		return IntKey(0), nil
	case KindNull:
		return StrKey(""), nil
	case KindFloat:
		return IntKey(floatToInt(v.Float)), nil
	default:
		return Key{}, NewError("Illegal offset type")
	}
}

func (k Key) String() string {
	if k.IsInt {
		return strconv.FormatInt(k.Int, 10)
	}
	return k.Str
}

func (k Key) Equal(other Key) bool {
	if k.IsInt != other.IsInt {
		return false
	}
	if k.IsInt {
		return k.Int == other.Int
	}
	return k.Str == other.Str
}

// Entry is one ordered key-value pair in a PHP array.
type Entry struct {
	Key Key
	Val Val
}

// Date represents a Carbon-like timestamp with its fixed UTC offset.
type Date struct {
	Time   time.Time
	Offset int // seconds east of UTC
}

// DateFromTime constructs a UTC Date from a Go time.Time.
func DateFromTime(t time.Time) Date {
	return Date{Time: t.UTC(), Offset: 0}
}

// ParseDate parses the formats producers send: Y-m-d, Y-m-d H:i[:s], ISO 8601 with T, optional fraction and Z/±HH:MM.
func ParseDate(text string) (Date, error) {
	failed := func() error {
		return NewError(fmt.Sprintf("Could not parse '%s': Failed to parse time string (%s) at position 0", text, text))
	}
	trimmed := strings.TrimSpace(text)
	var datePart, rest string
	if idx := strings.IndexAny(trimmed, "T "); idx >= 0 {
		datePart = trimmed[:idx]
		rest = strings.TrimSpace(trimmed[idx+1:])
	} else {
		datePart = trimmed
	}

	parts := strings.Split(datePart, "-")
	if len(parts) != 3 {
		return Date{}, failed()
	}
	year, err1 := strconv.Atoi(parts[0])
	month, err2 := strconv.Atoi(parts[1])
	day, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return Date{}, failed()
	}
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return Date{}, failed()
	}

	clock, zone := splitZone(rest)
	var hour, minute, second, nsec int
	if clock != "" {
		var ok bool
		hour, minute, second, nsec, ok = parseClock(clock)
		if !ok {
			return Date{}, failed()
		}
	}

	var offset int
	switch zone {
	case "", "Z", "z", "UTC":
		offset = 0
	default:
		var ok bool
		offset, ok = parseOffset(zone)
		if !ok {
			return Date{}, failed()
		}
	}

	loc := time.FixedZone("", offset)
	t := time.Date(year, time.Month(month), day, hour, minute, second, nsec, loc)
	// Verify calendar date didn't overflow (e.g. Feb 30).
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return Date{}, failed()
	}
	return Date{Time: t.UTC(), Offset: offset}, nil
}

// Format formats the date using PHP date() format characters.
func (d Date) Format(format string) (string, error) {
	local := d.Time.In(time.FixedZone("", d.Offset))
	var out strings.Builder
	runes := []rune(format)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		switch ch {
		case 'Y':
			fmt.Fprintf(&out, "%04d", local.Year())
		case 'y':
			y := local.Year() % 100
			if y < 0 {
				y += 100
			}
			fmt.Fprintf(&out, "%02d", y)
		case 'm':
			fmt.Fprintf(&out, "%02d", int(local.Month()))
		case 'n':
			out.WriteString(strconv.Itoa(int(local.Month())))
		case 'd':
			fmt.Fprintf(&out, "%02d", local.Day())
		case 'j':
			out.WriteString(strconv.Itoa(local.Day()))
		case 'H':
			fmt.Fprintf(&out, "%02d", local.Hour())
		case 'G':
			out.WriteString(strconv.Itoa(local.Hour()))
		case 'i':
			fmt.Fprintf(&out, "%02d", local.Minute())
		case 's':
			fmt.Fprintf(&out, "%02d", local.Second())
		case 'U':
			out.WriteString(strconv.FormatInt(d.Time.Unix(), 10))
		case 'D':
			out.WriteString(local.Weekday().String()[:3])
		case 'l':
			out.WriteString(local.Weekday().String())
		case 'N':
			out.WriteString(strconv.Itoa((int(local.Weekday())+6)%7 + 1))
		case 'w':
			out.WriteString(strconv.Itoa(int(local.Weekday())))
		case 'M':
			out.WriteString(local.Month().String()[:3])
		case 'F':
			out.WriteString(local.Month().String())
		case 'a':
			out.WriteString(local.Format("pm"))
		case 'A':
			out.WriteString(local.Format("PM"))
		case 'g':
			out.WriteString(local.Format("3"))
		case 'h':
			out.WriteString(local.Format("03"))
		case 't':
			out.WriteString(strconv.Itoa(time.Date(local.Year(), local.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()))
		case '\\':
			if i+1 < len(runes) {
				i++
				out.WriteRune(runes[i])
			}
		default:
			if unicode.IsLetter(ch) {
				return "", NewError(fmt.Sprintf("date(): the format character '%c' is not supported", ch))
			}
			out.WriteRune(ch)
		}
	}
	return out.String(), nil
}

// WholeDaysBetween mirrors Carbon 3 (int) diffInDays($other, true).
func (d Date) WholeDaysBetween(other Date) int64 {
	diff := other.Time.Unix() - d.Time.Unix()
	if diff < 0 {
		diff = -diff
	}
	return diff / 86400
}

func splitZone(rest string) (string, string) {
	if strings.HasSuffix(rest, "Z") || strings.HasSuffix(rest, "z") {
		return strings.TrimSpace(rest[:len(rest)-1]), "Z"
	}
	if strings.HasSuffix(rest, "UTC") {
		return strings.TrimSpace(rest[:len(rest)-3]), "UTC"
	}
	if idx := strings.LastIndexAny(rest, "+-"); idx > 0 {
		return strings.TrimSpace(rest[:idx]), rest[idx:]
	}
	return rest, ""
}

func parseClock(clock string) (hour, minute, second, nsec int, ok bool) {
	parts := strings.Split(clock, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, 0, false
	}
	var err error
	hour, err = strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, 0, 0, false
	}
	minute, err = strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, 0, 0, false
	}
	secPart := "0"
	if len(parts) == 3 {
		secPart = parts[2]
	}
	frac := ""
	if dot := strings.IndexByte(secPart, '.'); dot >= 0 {
		frac = secPart[dot+1:]
		secPart = secPart[:dot]
	}
	second, err = strconv.Atoi(secPart)
	if err != nil || second < 0 || second > 59 {
		return 0, 0, 0, 0, false
	}
	if frac != "" {
		for len(frac) < 9 {
			frac += "0"
		}
		nsec, err = strconv.Atoi(frac[:9])
		if err != nil || nsec < 0 {
			return 0, 0, 0, 0, false
		}
	}
	return hour, minute, second, nsec, true
}

func parseOffset(text string) (int, bool) {
	if len(text) == 0 {
		return 0, false
	}
	sign := 1
	switch text[0] {
	case '+':
		sign = 1
	case '-':
		sign = -1
	default:
		return 0, false
	}
	var digits strings.Builder
	for i := 1; i < len(text); i++ {
		if text[i] >= '0' && text[i] <= '9' {
			digits.WriteByte(text[i])
		}
	}
	d := digits.String()
	var hours, mins int
	var err error
	switch len(d) {
	case 2:
		hours, err = strconv.Atoi(d)
		if err != nil {
			return 0, false
		}
	case 4:
		hours, err = strconv.Atoi(d[:2])
		if err != nil {
			return 0, false
		}
		mins, err = strconv.Atoi(d[2:])
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if hours > 23 || mins > 59 {
		return 0, false
	}
	return sign * (hours*3600 + mins*60), true
}

// Val represents a PHP value as templates see it.
type Val struct {
	Kind   Kind
	Bool   bool
	nested int32 // how deep arrays are nested in the value, set when it is made
	Int    int64
	Float  float64
	Str    string
	Array  []Entry
	Date   Date
	Obj    Object // set for KindObject
	Safe   bool   // a string that is already HTML: {{ }} prints it as it is
	room   *room  // set for an array that push() made
}

// room is the storage of an array that push() made, with space for more. It makes
// a loop of pushes linear: only the value that ends where used ends may append.
type room struct {
	entries []Entry
	used    atomic.Int64
	offset  int64 // of the next key from the number of entries
}

// pushed returns the array v with more values at the end. v stays as it is.
func (v Val) pushed(values []Val) Val {
	n, total := len(v.Array), len(v.Array)+len(values)
	if len(values) == 0 {
		return v
	}
	r, nested := v.room, v.nested
	if r == nil || n == 0 || total > len(r.entries) || &r.entries[0] != &v.Array[0] ||
		!r.used.CompareAndSwap(int64(n), int64(total)) {
		nested = nesting(v.Array)
		r = &room{entries: make([]Entry, 2*total), offset: nextKey(v.Array).Int - int64(n)}
		r.used.Store(int64(total))
		copy(r.entries, v.Array)
	}
	for i, value := range values {
		r.entries[n+i] = Entry{Key: IntKey(int64(n+i) + r.offset), Val: value}
		nested = max(nested, value.nested+1)
	}
	return Val{Kind: KindArray, Array: r.entries[:total:total], nested: nested, room: r}
}

// HTMLVal returns a string that {{ }} prints without escaping, like Laravel's
// HtmlString.
func HTMLVal(s string) Val { return Val{Kind: KindStr, Str: s, Safe: true} }

// ObjectVal returns a value with properties and methods.
func ObjectVal(o Object) Val {
	if o == nil {
		return NullVal()
	}
	return Val{Kind: KindObject, Obj: o}
}

// nesting is how deep an array with these entries is nested. Comparing, printing
// and flattening recurse that deep, so Eval has a limit for it.
func nesting(entries []Entry) int32 {
	deepest := int32(0)
	for i := range entries {
		deepest = max(deepest, entries[i].Val.nested)
	}
	return deepest + 1
}

func timeFromUnix(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }

func NullVal() Val           { return Val{Kind: KindNull} }
func BoolVal(b bool) Val     { return Val{Kind: KindBool, Bool: b} }
func IntVal(n int64) Val     { return Val{Kind: KindInt, Int: n} }
func FloatVal(f float64) Val { return Val{Kind: KindFloat, Float: f} }
func StrVal(s string) Val    { return Val{Kind: KindStr, Str: s} }
func ArrayVal(e []Entry) Val { return Val{Kind: KindArray, Array: e, nested: nesting(e)} }
func DateVal(d Date) Val     { return Val{Kind: KindDate, Date: d} }

// ValFromAny converts a JSON-decoded Go value (or struct/map/slice) into a PHP Val.
func ValFromAny(v any) Val {
	if v == nil {
		return NullVal()
	}
	switch x := v.(type) {
	case Val:
		return x
	case Object:
		return ObjectVal(x)
	case Date:
		return DateVal(x)
	case []Val:
		return list(x)
	case []Entry:
		return ArrayVal(x)
	case map[string]Val:
		return valFromMap(x)
	case Scope:
		return valFromMap(x)
	case bool:
		return BoolVal(x)
	case int:
		return IntVal(int64(x))
	case int8:
		return IntVal(int64(x))
	case int16:
		return IntVal(int64(x))
	case int32:
		return IntVal(int64(x))
	case int64:
		return IntVal(x)
	case uint:
		return IntVal(int64(x))
	case uint8:
		return IntVal(int64(x))
	case uint16:
		return IntVal(int64(x))
	case uint32:
		return IntVal(int64(x))
	case uint64:
		return IntVal(int64(x))
	case float32:
		return numberFromFloat(float64(x))
	case float64:
		return numberFromFloat(x)
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return IntVal(i)
		}
		if f, err := x.Float64(); err == nil {
			return FloatVal(f)
		}
		return StrVal(x.String())
	case string:
		return StrVal(x)
	case []any:
		items := make([]Entry, len(x))
		for i, item := range x {
			items[i] = Entry{Key: IntKey(int64(i)), Val: ValFromAny(item)}
		}
		return ArrayVal(items)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		items := make([]Entry, 0, len(x))
		for _, k := range keys {
			items = append(items, Entry{Key: KeyFromName(k), Val: ValFromAny(x[k])})
		}
		return ArrayVal(items)
	default:
		// Normalize arbitrary Go structs/typed maps/slices via JSON roundtrip.
		raw, err := json.Marshal(v)
		if err != nil {
			return StrVal(fmt.Sprint(v))
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		var decoded any
		if err := dec.Decode(&decoded); err != nil {
			return NullVal()
		}
		return ValFromAny(decoded)
	}
}

func valFromMap(m map[string]Val) Val {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	items := make([]Entry, len(keys))
	for i, k := range keys {
		items[i] = Entry{Key: KeyFromName(k), Val: m[k]}
	}
	return ArrayVal(items)
}

func numberFromFloat(f float64) Val {
	if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && f >= math.MinInt64 && f <= math.MaxInt64 {
		return IntVal(int64(f))
	}
	return FloatVal(f)
}

// ToAny converts a Val back to JSON-compatible Go values.
func (v Val) ToAny() any {
	switch v.Kind {
	case KindNull, KindDate:
		return nil
	case KindBool:
		return v.Bool
	case KindInt:
		return v.Int
	case KindFloat:
		if math.IsNaN(v.Float) || math.IsInf(v.Float, 0) {
			return nil
		}
		return v.Float
	case KindStr:
		return v.Str
	case KindArray:
		isList := true
		for i, entry := range v.Array {
			if !entry.Key.Equal(IntKey(int64(i))) {
				isList = false
				break
			}
		}
		if isList {
			out := make([]any, len(v.Array))
			for i, entry := range v.Array {
				out[i] = entry.Val.ToAny()
			}
			return out
		}
		out := make(map[string]any, len(v.Array))
		for _, entry := range v.Array {
			out[entry.Key.String()] = entry.Val.ToAny()
		}
		return out
	default:
		return nil
	}
}

// IsNull reports whether v is PHP null.
func (v Val) IsNull() bool {
	return v.Kind == KindNull
}

// IsTruthy implements PHP truthiness.
func (v Val) IsTruthy() bool {
	switch v.Kind {
	case KindNull:
		return false
	case KindBool:
		return v.Bool
	case KindInt:
		return v.Int != 0
	case KindFloat:
		return v.Float != 0
	case KindStr:
		return v.Str != "" && v.Str != "0"
	case KindArray:
		return len(v.Array) > 0
	case KindDate, KindObject:
		return true
	default:
		return false
	}
}

// ToPHPString implements PHP (string) $value.
func (v Val) ToPHPString() (string, error) {
	switch v.Kind {
	case KindNull:
		return "", nil
	case KindBool:
		if v.Bool {
			return "1", nil
		}
		return "", nil
	case KindInt:
		return strconv.FormatInt(v.Int, 10), nil
	case KindFloat:
		return phpFloat(v.Float), nil
	case KindStr:
		return v.Str, nil
	case KindArray:
		return "", NewError("Array to string conversion")
	case KindDate:
		s, err := v.Date.Format("Y-m-d H:i:s")
		if err != nil {
			return "", nil
		}
		return s, nil
	case KindObject:
		if s, ok := v.Obj.(fmt.Stringer); ok {
			return s.String(), nil
		}
		return "", NewError("Object could not be converted to string")
	default:
		return "", nil
	}
}

// Get looks up a key in a PHP array.
func (v Val) Get(key Key) (Val, bool) {
	if v.Kind != KindArray {
		return NullVal(), false
	}
	for _, entry := range v.Array {
		if entry.Key.Equal(key) {
			return entry.Val, true
		}
	}
	return NullVal(), false
}

// StrictEq implements PHP ===.
func (v Val) StrictEq(other Val) bool {
	if v.Kind != other.Kind {
		return false
	}
	switch v.Kind {
	case KindNull:
		return true
	case KindBool:
		return v.Bool == other.Bool
	case KindInt:
		return v.Int == other.Int
	case KindFloat:
		return v.Float == other.Float
	case KindStr:
		return v.Str == other.Str
	case KindDate:
		return v.Date.Time.Equal(other.Date.Time) && v.Date.Offset == other.Date.Offset
	case KindArray:
		if len(v.Array) != len(other.Array) {
			return false
		}
		for i := range v.Array {
			if !v.Array[i].Key.Equal(other.Array[i].Key) || !v.Array[i].Val.StrictEq(other.Array[i].Val) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(v, other)
	}
}

// LooseEq implements PHP == for the value types templates compare.
func (v Val) LooseEq(other Val) bool {
	if v.Kind == KindArray && other.Kind == KindArray {
		if len(v.Array) != len(other.Array) {
			return false
		}
		at := other.finder()
		for i, entry := range v.Array {
			match, ok := at(i, entry.Key)
			if !ok || !entry.Val.LooseEq(match) {
				return false
			}
		}
		return true
	}
	if v.Kind == KindObject && other.Kind == KindObject {
		return v.StrictEq(other)
	}
	if v.Kind == KindStr && other.Kind == KindStr {
		if v.Str == other.Str {
			return true
		}
		if v.Str == "" || other.Str == "" || v.Str[0] > '9' || other.Str[0] > '9' {
			return false // only two numbers can be equal in another way
		}
	}
	return compareValues(v, other) == 0
}

// finder returns Get for many keys, of which each is likely at position i.
func (v Val) finder() func(i int, key Key) (Val, bool) {
	var positions map[Key]int
	return func(i int, key Key) (Val, bool) {
		if i < len(v.Array) && v.Array[i].Key.Equal(key) {
			return v.Array[i].Val, true
		}
		if positions == nil {
			positions = make(map[Key]int, len(v.Array))
			for i, entry := range v.Array {
				positions[entry.Key] = i
			}
		}
		if i, ok := positions[key]; ok {
			return v.Array[i].Val, true
		}
		return NullVal(), false
	}
}

func (v Val) asFloat64() (float64, bool) {
	switch v.Kind {
	case KindInt:
		return float64(v.Int), true
	case KindFloat:
		return v.Float, true
	default:
		return 0, false
	}
}

// phpFloat mirrors PHP (string) $float with precision=14.
func phpFloat(value float64) string {
	if math.IsNaN(value) {
		return "NAN"
	}
	if math.IsInf(value, 1) {
		return "INF"
	}
	if math.IsInf(value, -1) {
		return "-INF"
	}
	return floatText(strconv.FormatFloat(value, 'e', 13, 64), 14, "E")
}

// floatText lays out scientific notation like C's %G, with PHP's 1.0E+25 for a
// single digit.
func floatText(text string, precision int, mark string) string {
	mantissa, expStr, _ := strings.Cut(text, "e")
	exponent, _ := strconv.Atoi(expStr)
	sign := ""
	if strings.HasPrefix(mantissa, "-") {
		sign = "-"
		mantissa = mantissa[1:]
	}
	var digitsBuilder strings.Builder
	for i := 0; i < len(mantissa); i++ {
		if mantissa[i] >= '0' && mantissa[i] <= '9' {
			digitsBuilder.WriteByte(mantissa[i])
		}
	}
	digits := strings.TrimRight(digitsBuilder.String(), "0")
	if digits == "" {
		digits = "0"
	}

	if exponent >= -4 && exponent < precision {
		if exponent >= 0 {
			split := exponent + 1
			var whole, fraction string
			if len(digits) > split {
				whole = digits[:split]
				fraction = digits[split:]
			} else {
				whole = digits + strings.Repeat("0", split-len(digits))
			}
			if fraction == "" {
				return sign + whole
			}
			return sign + whole + "." + fraction
		}
		return sign + "0." + strings.Repeat("0", -exponent-1) + digits
	}

	rest := digits[1:]
	if rest == "" {
		rest = "0"
	}
	expSign := "+"
	absExp := exponent
	if exponent < 0 {
		expSign = "-"
		absExp = -exponent
	}
	return fmt.Sprintf("%s%s.%s%s%s%d", sign, digits[:1], rest, mark, expSign, absExp)
}
