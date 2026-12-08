package blade

import (
	"fmt"
	"slices"
	"strings"
)

// Func is a function, static method, object method, directive or condition that
// a program makes available to templates. Closures can capture request data.
type Func func(args []Val) (Val, error)

// Object is a value with properties, read as $object->name. A value that also
// implements Methods, Iterable or fmt.Stringer can be called, looped over or
// printed.
type Object interface {
	// Property returns the named property. A missing property reads as null.
	Property(name string) (Val, bool)
}

// Methods is implemented by objects with methods: $object->name(...).
type Methods interface {
	Call(method string, args []Val) (Val, error)
}

// Iterable is implemented by objects that @foreach and count() can walk.
type Iterable interface {
	Entries() []Entry
}

// Record is an Object assembled from maps.
type Record struct {
	Properties map[string]Val
	Methods    map[string]Func
	Items      []Entry // what @foreach and count() see
}

// Property implements Object.
func (r *Record) Property(name string) (Val, bool) {
	v, ok := r.Properties[name]
	return v, ok
}

// Call implements Methods.
func (r *Record) Call(method string, args []Val) (Val, error) {
	fn, ok := r.Methods[method]
	if !ok {
		return NullVal(), NewError(fmt.Sprintf("Call to undefined method %s()", method))
	}
	return fn(args)
}

// Entries implements Iterable.
func (r *Record) Entries() []Entry { return r.Items }

// errorBag behaves like Laravel's $errors.
type errorBag struct{ messages map[string][]string }

// ErrorBag returns an object that behaves like Laravel's $errors in templates:
// has, first, get, all, any, count, isEmpty and isNotEmpty. A nil map is an
// empty bag.
func ErrorBag(messages map[string][]string) Val {
	return ObjectVal(&errorBag{messages: messages})
}

func (b *errorBag) Property(string) (Val, bool) { return NullVal(), false }

func (b *errorBag) all() []string {
	keys := make([]string, 0, len(b.messages))
	for k := range b.messages {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		out = append(out, b.messages[k]...)
	}
	return out
}

func (b *errorBag) Call(method string, args []Val) (Val, error) {
	key := ""
	if len(args) > 0 {
		var err error
		if key, err = args[0].ToPHPString(); err != nil {
			return NullVal(), err
		}
	}
	matching := func() []string {
		if len(args) == 0 {
			return b.all()
		}
		if prefix, ok := strings.CutSuffix(key, "*"); ok {
			var out []string
			for name, messages := range b.messages {
				if strings.HasPrefix(name, prefix) {
					out = append(out, messages...)
				}
			}
			slices.Sort(out)
			return out
		}
		return b.messages[key]
	}
	switch strings.ToLower(method) {
	case "has":
		return BoolVal(len(matching()) > 0), nil
	case "first":
		if m := matching(); len(m) > 0 {
			return StrVal(m[0]), nil
		}
		return StrVal(""), nil
	case "get":
		return listOfStrings(matching()), nil
	case "all":
		return listOfStrings(b.all()), nil
	case "getbag": // only the default bag holds messages
		if key == "" || key == "default" {
			return ObjectVal(b), nil
		}
		return ErrorBag(nil), nil
	case "any", "isnotempty":
		return BoolVal(len(b.all()) > 0), nil
	case "isempty":
		return BoolVal(len(b.all()) == 0), nil
	case "count":
		return IntVal(int64(len(b.all()))), nil
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method MessageBag::%s()", method))
}
