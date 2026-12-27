package blade

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// dataGet reads a "dot.separated" path from nested arrays and objects, where `*`
// is every item, and {first} and {last} are one of them.
func dataGet(v Val, path string) (Val, bool) {
	segments := strings.Split(path, ".")
	for i, segment := range segments {
		entries, _ := entriesOf(v)
		switch {
		case segment == "*":
			if _, ok := entriesOf(v); !ok {
				return NullVal(), false
			}
			rest := segments[i+1:]
			items := arrayValues(ArrayVal(entries))
			if len(rest) == 0 {
				return list(items), true
			}
			for n := range items {
				items[n], _ = dataGet(items[n], strings.Join(rest, "."))
			}
			if slices.Contains(rest, "*") { // one list, not a list of lists
				var lists [][]Entry
				for _, item := range items {
					lists = append(lists, item.Array)
				}
				return ArrayVal(mergeEntries(lists...)), true
			}
			return list(items), true
		case segment == "{first}" && len(entries) > 0:
			v = entries[0].Val
			continue
		case segment == "{last}" && len(entries) > 0:
			v = entries[len(entries)-1].Val
			continue
		}
		next, found, _ := property(v, segment)
		if !found {
			return NullVal(), false
		}
		v = next
	}
	return v, true
}

// callable returns v when it is a closure or FuncVal.
func callable(v Val) (Invocable, bool) {
	if v.Kind != KindObject {
		return nil, false
	}
	f, ok := v.Obj.(Invocable)
	return f, ok
}

// retriever makes the function behind a collection argument that is a callback,
// a "dot.path" to read from each item, or nothing for the item itself.
func retriever(arg Val) func(v Val, k Key) (Val, error) {
	if f, ok := callable(arg); ok {
		return func(v Val, k Key) (Val, error) { return f.Invoke([]Val{v, keyToVal(k)}) }
	}
	if arg.IsNull() {
		return func(v Val, _ Key) (Val, error) { return v, nil }
	}
	path, err := arg.ToPHPString()
	return func(v Val, _ Key) (Val, error) {
		item, _ := dataGet(v, path)
		return item, err
	}
}

// filterEntries keeps the entries for which keep is true, with their keys.
func filterEntries(entries []Entry, keep func(Val, Key) (bool, error)) ([]Entry, error) {
	out := []Entry{}
	for _, e := range entries {
		ok, err := keep(e.Val, e.Key)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// matcher is the test of where(key[, operator], value) or of a callback.
func matcher(args []Val) (func(Val, Key) (bool, error), error) {
	if f, ok := callable(args[0]); ok {
		return func(v Val, k Key) (bool, error) {
			result, err := f.Invoke([]Val{v, keyToVal(k)})
			return result.IsTruthy(), err
		}, nil
	}
	get := retriever(args[0])
	operator, want := "==", BoolVal(true)
	switch len(args) {
	case 1:
		return func(v Val, k Key) (bool, error) {
			item, err := get(v, k)
			return item.IsTruthy(), err
		}, nil
	case 2:
		want = args[1]
	default:
		op, err := args[1].ToPHPString()
		if err != nil {
			return nil, err
		}
		operator, want = op, args[2]
	}
	return func(v Val, k Key) (bool, error) {
		item, err := get(v, k)
		if err != nil {
			return false, err
		}
		switch operator {
		case "=", "==":
			return item.LooseEq(want), nil
		case "===":
			return item.StrictEq(want), nil
		case "!=", "<>":
			return !item.LooseEq(want), nil
		case "!==":
			return !item.StrictEq(want), nil
		case "<":
			return compareValues(item, want) < 0, nil
		case "<=":
			return compareValues(item, want) <= 0, nil
		case ">":
			return compareValues(want, item) < 0, nil
		case ">=":
			return compareValues(want, item) <= 0, nil
		}
		return false, NewError("Unsupported operator " + operator)
	}, nil
}

func arg(args []Val, i int) Val {
	if i < len(args) {
		return args[i]
	}
	return NullVal()
}

// mergeEntries is array_merge: string keys overwrite, numbers are renumbered.
func mergeEntries(arrays ...[]Entry) []Entry {
	out := []Entry{}
	var next int64
	for _, entries := range arrays {
		for _, e := range entries {
			if e.Key.IsInt {
				out = append(out, Entry{Key: IntKey(next), Val: e.Val})
				next++
			} else {
				out = setEntry(out, e.Key, e.Val)
			}
		}
	}
	return out
}

func sliceEntries(entries []Entry, offset, length int) []Entry {
	if offset < 0 {
		offset = max(len(entries)+offset, 0)
	}
	offset = min(offset, len(entries))
	end := offset + min(length, len(entries))
	if length < 0 {
		end = len(entries) + length
	}
	end = min(max(end, offset), len(entries))
	return slices.Clone(entries[offset:end])
}

func sum(values []Val) (Val, error) {
	total := IntVal(0)
	var err error
	for _, v := range values {
		if v.IsNull() {
			continue
		}
		if total, err = arithmetic("+", total, v); err != nil {
			return NullVal(), err
		}
	}
	return total, nil
}

// arrayMethod provides the Laravel collection methods that templates call on
// lists of data.
func arrayMethod(target Val, method string, args []Val, env Env) (Val, error) {
	entries := target.Array
	values := arrayValues(target)
	retrieved := func(by Val) ([]Val, error) {
		get := retriever(by)
		out := make([]Val, len(entries))
		for i, e := range entries {
			v, err := get(e.Val, e.Key)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	withValues := func(vals []Val) Val {
		out := slices.Clone(entries)
		for i := range out {
			out[i].Val = vals[i]
		}
		return ArrayVal(out)
	}
	intArg := func(i, fallback int) int {
		if v := arg(args, i); !v.IsNull() {
			return int(ToPHPInt(v))
		}
		return fallback
	}
	// firstMatch returns the first or last item that passes the test.
	firstMatch := func(candidates []Entry, test []Val, fallback Val) (Val, error) {
		if len(test) == 0 || test[0].IsNull() {
			if len(candidates) > 0 {
				return candidates[0].Val, nil
			}
			return fallback, nil
		}
		matches, err := matcher(test)
		if err != nil {
			return NullVal(), err
		}
		for _, e := range candidates {
			ok, err := matches(e.Val, e.Key)
			if err != nil {
				return NullVal(), err
			}
			if ok {
				return e.Val, nil
			}
		}
		return fallback, nil
	}

	switch method {
	case "count":
		return IntVal(int64(len(entries))), nil
	case "isEmpty":
		return BoolVal(len(entries) == 0), nil
	case "isNotEmpty":
		return BoolVal(len(entries) > 0), nil
	case "all", "toArray", "collect":
		return target, nil
	case "first":
		return firstMatch(entries, args[:min(len(args), 1)], arg(args, 1))
	case "last":
		reversed := slices.Clone(entries)
		slices.Reverse(reversed)
		return firstMatch(reversed, args[:min(len(args), 1)], arg(args, 1))
	case "values":
		return list(values), nil
	case "keys":
		keys := make([]Val, len(entries))
		for i, e := range entries {
			keys[i] = keyToVal(e.Key)
		}
		return list(keys), nil
	case "reverse":
		reversed := slices.Clone(entries)
		slices.Reverse(reversed)
		return ArrayVal(reversed), nil
	case "toJson":
		return callFunction("json_encode", append([]Val{target}, args...), env)
	case "flatten":
		return list(flatten(target, ToPHPInt(arg(args, 0)), nil)), nil
	case "implode":
		glue, items := arg(args, 0), values
		_, isCallback := callable(arg(args, 0))
		if len(args) == 2 || isCallback {
			var err error
			if items, err = retrieved(args[0]); err != nil {
				return NullVal(), err
			}
			glue = arg(args, 1)
		}
		return join(items, glue, glue)
	case "join":
		final := arg(args, 1)
		if final.IsNull() || (final.Kind == KindStr && final.Str == "") {
			final = arg(args, 0)
		}
		return join(values, arg(args, 0), final)
	case "sum", "avg", "average", "max", "min":
		items, err := retrieved(arg(args, 0))
		if err != nil {
			return NullVal(), err
		}
		items = slices.DeleteFunc(items, func(v Val) bool { return v.IsNull() })
		switch {
		case method == "sum":
			return sum(items)
		case len(items) == 0:
			return NullVal(), nil
		case method == "max":
			return slices.MaxFunc(items, compareValues), nil
		case method == "min":
			return slices.MinFunc(items, compareValues), nil
		}
		total, err := sum(items)
		if err != nil {
			return NullVal(), err
		}
		return arithmetic("/", total, IntVal(int64(len(items))))
	case "unique":
		if arg(args, 0).IsNull() && !arg(args, 1).IsTruthy() {
			// array_unique($items, SORT_REGULAR): sort, then drop what equals the one before.
			order := sortedOrder(values, compareValues)
			drop := make([]bool, len(values))
			for i, last := 1, 0; i < len(order); i++ {
				if values[order[last]].LooseEq(values[order[i]]) {
					drop[order[i]] = true
				} else {
					last = i
				}
			}
			out := []Entry{}
			for i, e := range entries {
				if !drop[i] {
					out = append(out, e)
				}
			}
			return ArrayVal(out), nil
		}
		items, err := retrieved(arg(args, 0))
		if err != nil {
			return NullVal(), err
		}
		out := []Entry{}
		seen := []Val{}
		for i, v := range items {
			same := v.LooseEq
			if arg(args, 1).IsTruthy() {
				same = v.StrictEq
			}
			if !slices.ContainsFunc(seen, same) {
				seen = append(seen, v)
				out = append(out, entries[i])
			}
		}
		return ArrayVal(out), nil
	case "sort", "sortDesc", "sortBy", "sortByDesc":
		by, flags, sign := arg(args, 0), arg(args, 1), 1
		if method == "sortDesc" || (method == "sort" && by.Kind == KindInt) {
			by, flags = NullVal(), by
		}
		if flags.IsTruthy() { // SORT_REGULAR is 0
			return NullVal(), NewError(method + "(): sort flags are not supported")
		}
		if strings.HasSuffix(method, "Desc") || (method == "sortBy" && arg(args, 2).IsTruthy()) {
			sign = -1
		}
		comparator, isComparator := callable(by)
		if isComparator = isComparator && method == "sort"; isComparator {
			by = NullVal()
		} else if method == "sort" && !by.IsNull() {
			return NullVal(), NewError("sort() needs a closure")
		}
		items, err := retrieved(by)
		if err != nil {
			return NullVal(), err
		}
		order := sortedOrder(items, func(a, b Val) int {
			if !isComparator {
				return sign * compareValues(a, b)
			}
			result, failed := comparator.Invoke([]Val{a, b})
			if failed == nil && result.Kind == KindBool && !result.Bool {
				// Like PHP: false is "not greater", so ask the other way round.
				result, failed = comparator.Invoke([]Val{b, a})
				result = IntVal(-ToPHPInt(result))
			}
			if failed != nil {
				err = failed
			}
			return cmp.Compare(ToPHPInt(result), 0)
		})
		if err != nil {
			return NullVal(), err
		}
		out := make([]Entry, len(order))
		for i, from := range order {
			out[i] = entries[from]
		}
		return ArrayVal(out), nil
	case "sortKeys":
		if arg(args, 0).IsTruthy() {
			return NullVal(), NewError("sortKeys(): sort flags are not supported")
		}
		sign := 1
		if arg(args, 1).IsTruthy() { // $descending
			sign = -1
		}
		out := slices.Clone(entries)
		slices.SortStableFunc(out, func(a, b Entry) int { return sign * compareValues(keyToVal(a.Key), keyToVal(b.Key)) })
		return ArrayVal(out), nil
	case "filter", "reject":
		if len(args) == 0 {
			args = []Val{NullVal()}
		}
		matches := func(v Val, k Key) (bool, error) {
			result, err := retriever(args[0])(v, k)
			return result.IsTruthy(), err
		}
		out, err := filterEntries(entries, func(v Val, k Key) (bool, error) {
			ok, err := matches(v, k)
			return ok == (method == "filter"), err
		})
		return ArrayVal(out), err
	}

	if len(args) == 0 {
		return NullVal(), NewError(fmt.Sprintf("Call to a member function %s() on array", method))
	}
	switch method {
	case "has":
		for _, name := range args {
			k, err := KeyFromVal(name)
			if err != nil {
				return NullVal(), err
			}
			if _, ok := target.Get(k); !ok {
				return BoolVal(false), nil
			}
		}
		return BoolVal(true), nil
	case "get":
		k, err := KeyFromVal(args[0])
		if err != nil {
			return NullVal(), err
		}
		if v, ok := target.Get(k); ok {
			return v, nil
		}
		return arg(args, 1), nil
	case "contains":
		if _, ok := callable(args[0]); !ok && len(args) == 1 {
			return BoolVal(slices.ContainsFunc(values, args[0].LooseEq)), nil
		}
		matches, err := matcher(args)
		if err != nil {
			return NullVal(), err
		}
		found, err := filterEntries(entries, matches)
		return BoolVal(len(found) > 0), err
	case "where":
		matches, err := matcher(args)
		if err != nil {
			return NullVal(), err
		}
		out, err := filterEntries(entries, matches)
		return ArrayVal(out), err
	case "firstWhere":
		return firstMatch(entries, args, NullVal())
	case "whereIn", "whereNotIn":
		wanted, _ := entriesOf(arg(args, 1))
		get := retriever(args[0])
		out, err := filterEntries(entries, func(v Val, k Key) (bool, error) {
			item, err := get(v, k)
			in := slices.ContainsFunc(wanted, func(w Entry) bool { return equal(item, w.Val, arg(args, 2)) })
			return in == (method == "whereIn"), err
		})
		return ArrayVal(out), err
	case "map":
		items, err := retrieved(args[0])
		if err != nil {
			return NullVal(), err
		}
		return withValues(items), nil
	case "each":
		f, ok := callable(args[0])
		if !ok {
			return NullVal(), NewError("each() needs a callback")
		}
		for _, e := range entries {
			result, err := f.Invoke([]Val{e.Val, keyToVal(e.Key)})
			if err != nil {
				return NullVal(), err
			}
			if result.Kind == KindBool && !result.Bool {
				break
			}
		}
		return target, nil
	case "pluck":
		items, err := retrieved(args[0])
		if err != nil {
			return NullVal(), err
		}
		if len(args) < 2 {
			return list(items), nil
		}
		keys, err := retrieved(args[1])
		if err != nil {
			return NullVal(), err
		}
		out := []Entry{}
		for i, v := range items {
			k, err := KeyFromVal(keys[i])
			if err != nil {
				return NullVal(), err
			}
			out = setEntry(out, k, v)
		}
		return ArrayVal(out), nil
	case "keyBy", "groupBy":
		keys, err := retrieved(args[0])
		if err != nil {
			return NullVal(), err
		}
		out := []Entry{}
		for i, e := range entries {
			k, err := KeyFromVal(keys[i])
			if err != nil {
				return NullVal(), err
			}
			if method == "keyBy" {
				out = setEntry(out, k, e.Val)
				continue
			}
			group, _ := ArrayVal(out).Get(k)
			at := IntKey(int64(len(group.Array)))
			if arg(args, 1).IsTruthy() { // $preserveKeys
				at = e.Key
			}
			out = setEntry(out, k, ArrayVal(setEntry(group.Array, at, e.Val)))
		}
		return ArrayVal(out), nil
	case "take":
		n := intArg(0, 0)
		if n < 0 {
			return ArrayVal(sliceEntries(entries, n, len(entries))), nil
		}
		return ArrayVal(sliceEntries(entries, 0, n)), nil
	case "skip":
		return ArrayVal(sliceEntries(entries, max(intArg(0, 0), 0), len(entries))), nil
	case "slice":
		return ArrayVal(sliceEntries(entries, intArg(0, 0), intArg(1, len(entries)))), nil
	case "chunk":
		size := intArg(0, 0)
		if size < 1 {
			return list(nil), nil
		}
		var chunks []Val
		for i := 0; i < len(entries); i += size {
			chunk := ArrayVal(sliceEntries(entries, i, size))
			if len(args) > 1 && !args[1].IsTruthy() { // $preserveKeys
				chunk = list(arrayValues(chunk))
			}
			chunks = append(chunks, chunk)
		}
		return list(chunks), nil
	case "merge", "concat":
		other, ok := entriesOf(args[0])
		if !ok {
			return NullVal(), NewError(method + "() needs an array")
		}
		if method == "concat" {
			return list(append(values, arrayValues(ArrayVal(other))...)), nil
		}
		return ArrayVal(mergeEntries(entries, other)), nil
	case "push":
		return ArrayVal(append(slices.Clone(entries), mergeKeys(entries, args)...)), nil
	case "only", "except":
		names := args
		if more, ok := entriesOf(args[0]); ok {
			names = arrayValues(ArrayVal(more))
		}
		out, err := filterEntries(entries, func(_ Val, k Key) (bool, error) {
			named := slices.ContainsFunc(names, func(name Val) bool {
				key, err := KeyFromVal(name)
				return err == nil && key.Equal(k)
			})
			return named == (method == "only"), nil
		})
		return ArrayVal(out), err
	case "search":
		for _, e := range entries {
			same := e.Val.LooseEq
			if arg(args, 1).IsTruthy() {
				same = e.Val.StrictEq
			}
			if same(args[0]) {
				return keyToVal(e.Key), nil
			}
		}
		return BoolVal(false), nil
	}
	return NullVal(), NewError(fmt.Sprintf("Call to a member function %s() on array", method))
}

// mergeKeys numbers values appended after the entries of an array.
// sortedOrder is the order that sorting values gives, by position. PHP compares
// neighbours from left to right and Go from right to left, which matters when
// compare does not order the values, as '10' < '9a' < '9e0' < '10'.
func sortedOrder(values []Val, compare func(a, b Val) int) []int {
	order := make([]int, len(values))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return -compare(values[b], values[a]) })
	return order
}

func mergeKeys(entries []Entry, values []Val) []Entry {
	next := nextKey(entries).Int
	out := make([]Entry, len(values))
	for i, v := range values {
		out[i] = Entry{Key: IntKey(next + int64(i)), Val: v}
	}
	return out
}

// join glues values, using final before the last one.
func join(values []Val, glue, final Val) (Val, error) {
	separators, err := stringArgs([]Val{glue, final}, 2)
	if err != nil {
		return NullVal(), err
	}
	var b strings.Builder
	for i, v := range values {
		s, err := v.ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		switch {
		case i == 0:
		case i == len(values)-1:
			b.WriteString(separators[1])
		default:
			b.WriteString(separators[0])
		}
		b.WriteString(s)
	}
	return StrVal(b.String()), nil
}
