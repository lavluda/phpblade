package blade

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Component backs a class based component, registered in Env.Components under
// its tag name. It receives the attributes of the tag by variable name and
// returns the view to render ("" for components.<name>) and the variables to add
// to it. A returned variable that has the name of an attribute consumes it: it
// is left out of $attributes, as a constructor argument is in Laravel.
type Component func(attributes Scope) (view string, data Scope, err error)

// ---- the attribute bag ----

// attributeBag is Laravel's ComponentAttributeBag, the $attributes variable.
type attributeBag struct{ entries []Entry }

func bagVal(entries []Entry) Val {
	return Val{Kind: KindObject, Obj: &attributeBag{entries: entries}, Safe: true, nested: nesting(entries)}
}

func (b *attributeBag) Property(name string) (Val, bool) {
	return ArrayVal(b.entries).Get(KeyFromName(name))
}

func (b *attributeBag) Entries() []Entry { return b.entries }

// InstanceOf implements Classed.
func (b *attributeBag) InstanceOf(class string) bool {
	return strings.HasSuffix(class, "ComponentAttributeBag")
}

// Invoke is $attributes([...]), which merges defaults.
func (b *attributeBag) Invoke(args []Val) (Val, error) { return b.Call("merge", args) }

func (b *attributeBag) String() string {
	var out strings.Builder
	for _, e := range b.entries {
		key := e.Key.String()
		value := ""
		switch {
		case e.Val.IsNull() || (e.Val.Kind == KindBool && !e.Val.Bool):
			continue
		case e.Val.Kind == KindBool:
			if key != "x-data" && !strings.HasPrefix(key, "wire:") {
				value = key
			}
		default:
			value = attributeText(e.Val)
		}
		out.WriteString(" " + key + `="` + strings.ReplaceAll(phpTrim(value), `"`, `\"`) + `"`)
	}
	return strings.TrimSpace(out.String())
}

// attributeText is what an attribute prints. An object that is not HTML comes
// here unescaped: merge keeps it as it is.
func attributeText(v Val) string {
	text, _ := v.ToPHPString()
	if v.Kind == KindObject && !v.Safe {
		return Escape(text)
	}
	return text
}

func phpTrim(s string) string { return strings.Trim(s, " \t\n\r\x00\x0b") }

// appendable is the value of $attributes->prepends(...).
type appendable struct{ value Val }

func (appendable) Property(string) (Val, bool) { return NullVal(), false }

// sanitize escapes a bound attribute value that prints as text, as Laravel does
// before it enters the bag.
func sanitize(v Val) Val {
	if v.Safe {
		return v
	}
	switch v.Kind {
	case KindStr:
		return StrVal(Escape(v.Str))
	case KindObject:
		if s, ok := v.Obj.(fmt.Stringer); ok {
			return StrVal(Escape(s.String()))
		}
	}
	return v
}

func finish(s, suffix string) string { return strings.TrimRight(s, suffix) + suffix }

// merge is ComponentAttributeBag::merge: class and style are appended to the
// defaults, other attributes replace them.
func (b *attributeBag) merge(defaults []Entry, escape bool) []Entry {
	prepared := slices.Clone(defaults)
	appends := map[string]string{}
	for i, d := range prepared {
		value := d.Val
		if a, ok := value.Obj.(appendable); ok && value.Kind == KindObject {
			value = a.value
			appends[d.Key.String()], _ = value.ToPHPString()
		}
		if escape && (value.Kind == KindStr || value.Kind == KindInt || value.Kind == KindFloat) && !value.Safe {
			text, _ := value.ToPHPString()
			value = StrVal(Escape(text))
		}
		prepared[i].Val = value
	}
	var joined, others []Entry
	for _, e := range b.entries {
		key := e.Key.String()
		if _, ok := appends[key]; !ok && key != "class" && key != "style" {
			others = append(others, e)
			continue
		}
		preset, _ := ArrayVal(prepared).Get(e.Key)
		first, value := attributeText(preset), attributeText(e.Val)
		if key == "style" {
			value = finish(value, ";")
			if first != "" {
				first = finish(first, ";")
			}
		}
		parts := []string{}
		for _, part := range []string{first, value} {
			if part != "" && part != "0" && !slices.Contains(parts, part) {
				parts = append(parts, part)
			}
		}
		joined = append(joined, Entry{Key: e.Key, Val: StrVal(strings.Join(parts, " "))})
	}
	for _, e := range slices.Concat(joined, others) {
		prepared = setEntry(prepared, e.Key, e.Val)
	}
	return prepared
}

func (b *attributeBag) filter(keep func(key string, v Val) (bool, error)) (Val, error) {
	out, err := filterEntries(b.entries, func(v Val, k Key) (bool, error) { return keep(k.String(), v) })
	return bagVal(out), err
}

// stringList reads the arguments of only('a', 'b') or only(['a', 'b']).
func stringList(args []Val) ([]string, error) {
	var out []string
	for _, a := range args {
		values := []Val{a}
		if entries, ok := entriesOf(a); ok {
			values = arrayValues(ArrayVal(entries))
		}
		for _, v := range values {
			s, err := v.ToPHPString()
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// Call implements Methods.
func (b *attributeBag) Call(method string, args []Val) (Val, error) {
	switch method {
	case "merge":
		defaults, _ := entriesOf(arg(args, 0))
		escape := len(args) < 2 || args[1].IsTruthy()
		return bagVal(b.merge(defaults, escape)), nil
	case "class":
		classes, err := cssClasses(arg(args, 0))
		return bagVal(b.merge([]Entry{{Key: StrKey("class"), Val: StrVal(classes)}}, true)), err
	case "style":
		styles, err := cssStyles(arg(args, 0))
		return bagVal(b.merge([]Entry{{Key: StrKey("style"), Val: StrVal(styles)}}, true)), err
	case "prepends":
		v := ObjectVal(appendable{arg(args, 0)})
		v.nested = arg(args, 0).nested + 1
		return v, nil
	case "only", "except":
		if arg(args, 0).IsNull() {
			return bagVal(b.entries), nil
		}
		names, err := stringList(args)
		if err != nil {
			return NullVal(), err
		}
		return b.filter(func(key string, _ Val) (bool, error) { return slices.Contains(names, key) == (method == "only"), nil })
	case "filter":
		f, ok := callable(arg(args, 0))
		if !ok {
			return NullVal(), NewError("filter() needs a callback")
		}
		return b.filter(func(key string, v Val) (bool, error) {
			result, err := f.Invoke([]Val{v, StrVal(key)})
			return result.IsTruthy(), err
		})
	case "whereStartsWith", "thatStartWith", "whereDoesntStartWith":
		prefixes, err := stringList(args)
		if err != nil {
			return NullVal(), err
		}
		return b.filter(func(key string, _ Val) (bool, error) {
			starts := slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(key, p) })
			return starts == (method != "whereDoesntStartWith"), nil
		})
	case "get":
		key, err := arg(args, 0).ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		if v, ok := b.Property(key); ok && !v.IsNull() {
			return v, nil
		}
		return arg(args, 1), nil
	case "has", "hasAny", "missing":
		names, err := stringList(args)
		if err != nil {
			return NullVal(), err
		}
		found := 0
		for _, name := range names {
			if _, ok := b.Property(name); ok {
				found++
			}
		}
		switch method {
		case "has":
			return BoolVal(found == len(names)), nil
		case "missing":
			return BoolVal(found != len(names)), nil
		}
		return BoolVal(found > 0), nil
	case "first":
		if len(b.entries) > 0 {
			return b.entries[0].Val, nil
		}
		return arg(args, 0), nil
	case "getAttributes", "all", "toArray":
		return ArrayVal(b.entries), nil
	case "isEmpty":
		return BoolVal(b.String() == ""), nil
	case "isNotEmpty":
		return BoolVal(b.String() != ""), nil
	case "toHtml", "__toString":
		return HTMLVal(b.String()), nil
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method ComponentAttributeBag::%s()", method))
}

// cssClasses is Arr::toCssClasses.
func cssClasses(v Val) (string, error) {
	entries, ok := entriesOf(v)
	if !ok {
		entries = []Entry{{Key: IntKey(0), Val: v}}
	}
	var out []string
	for _, e := range entries {
		class := e.Key.String()
		if e.Key.IsInt {
			s, err := e.Val.ToPHPString()
			if err != nil {
				return "", err
			}
			class = s
		} else if !e.Val.IsTruthy() {
			continue
		}
		out = append(out, class)
	}
	return strings.Join(out, " "), nil
}

// cssStyles is Arr::toCssStyles.
func cssStyles(v Val) (string, error) {
	entries, ok := entriesOf(v)
	if !ok {
		entries = []Entry{{Key: IntKey(0), Val: v}}
	}
	var out []string
	for _, e := range entries {
		style := e.Key.String()
		if e.Key.IsInt {
			s, err := e.Val.ToPHPString()
			if err != nil {
				return "", err
			}
			style = s
		} else if !e.Val.IsTruthy() {
			continue
		}
		out = append(out, finish(style, ";"))
	}
	return strings.Join(out, " "), nil
}

// ---- slots ----

// componentSlot is Laravel's ComponentSlot: $slot and named slots.
type componentSlot struct {
	html       string
	attributes []Entry
}

func slotVal(html string, attributes []Entry) Val {
	return Val{Kind: KindObject, Obj: &componentSlot{html: html, attributes: attributes}, Safe: true, nested: nesting(attributes)}
}

func (s *componentSlot) String() string { return s.html }

func (s *componentSlot) Property(name string) (Val, bool) {
	if name == "attributes" {
		return bagVal(s.attributes), true
	}
	return NullVal(), false
}

var htmlComment = regexp.MustCompile(`<!--[\s\S]*?-->`)

// Call implements Methods.
func (s *componentSlot) Call(method string, args []Val) (Val, error) {
	switch method {
	case "isEmpty":
		return BoolVal(s.html == ""), nil
	case "isNotEmpty":
		return BoolVal(s.html != ""), nil
	case "hasActualContent":
		if f, ok := callable(arg(args, 0)); ok {
			result, err := f.Invoke([]Val{StrVal(s.html)})
			return BoolVal(result.Kind != KindStr || result.Str != ""), err
		}
		return BoolVal(phpTrim(htmlComment.ReplaceAllString(s.html, "")) != ""), nil
	case "toHtml", "__toString":
		return HTMLVal(s.html), nil
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method ComponentSlot::%s()", method))
}

// ---- rendering ----

// attributeValues evaluates the attributes of a tag: raw for the variables and
// bag for $attributes, where bound strings are escaped. A dynamic component
// without a class passes its text attributes on as bound ones.
func (r *run) attributeValues(attributes []Attribute, textIsBound bool, scope Scope) (raw, bag []Entry, err error) {
	for _, attr := range attributes {
		var value, safe Val
		switch {
		case attr.Expr != nil:
			if value, err = r.eval(attr.Expr, scope); err != nil {
				return nil, nil, err
			}
			safe = sanitize(value)
		default:
			text, err := r.capture(attr.Value, scope)
			if err != nil {
				return nil, nil, err
			}
			value = StrVal(text)
			safe = value
			if textIsBound {
				safe = sanitize(value)
			}
		}
		key := KeyFromName(attr.Name)
		raw = setEntry(raw, key, value)
		bag = setEntry(bag, key, safe)
	}
	return raw, bag, nil
}

// componentView finds the view of an anonymous component.
func (r *run) componentView(name string) (string, bool) {
	base := "components." + name
	for _, view := range []string{base, base + ".index", base + base[strings.LastIndex(base, "."):]} {
		if r.Exists(view) {
			return view, true
		}
	}
	return base, false
}

// renderComponent renders a component view. The body of the tag fills $slot and
// the named slots; consumed is what @aware can read inside the component.
func (r *run) renderComponent(view string, data Scope, consumed Scope, body []Node, scope Scope, out *strings.Builder) error {
	slots := Scope{}
	outerSlots, outerAware := r.slots, r.aware
	defer func() { r.slots, r.aware = outerSlots, outerAware }()

	aware := maps.Clone(outerAware)
	if aware == nil {
		aware = Scope{}
	}
	maps.Copy(aware, consumed)

	r.slots, r.aware = slots, aware
	content, err := r.capture(body, scope)
	if err != nil {
		return err
	}
	data["slot"] = slotVal(phpTrim(content), nil)
	maps.Copy(data, slots)
	maps.Copy(aware, slots)

	r.slots = nil
	rendered, err := r.view(view, data)
	if err != nil {
		return err
	}
	out.WriteString(rendered)
	return nil
}

// dynamicName is what <x-dynamic-component> takes as a component or attribute name.
var dynamicName = regexp.MustCompile(`^[\w\-:.]+$`)

// component renders <x-name>. The view sees the shared variables, the
// attributes, $attributes, $slot and the named slots.
func (r *run) component(node *Node, scope Scope, out *strings.Builder) error {
	name, attributes := node.Name, node.Attributes
	if name == "dynamic-component" {
		i := slices.IndexFunc(attributes, func(a Attribute) bool { return a.Name == "component" })
		if i < 0 {
			return NewError("<x-dynamic-component> needs a component attribute")
		}
		values, _, err := r.attributeValues(attributes[i:i+1], false, scope)
		if err != nil {
			return err
		}
		if name, err = values[0].Val.ToPHPString(); err != nil {
			return err
		}
		if !dynamicName.MatchString(name) {
			return NewError(fmt.Sprintf("Invalid component name [%s].", name))
		}
		attributes = slices.Delete(slices.Clone(attributes), i, i+1)
	}
	short := stripNamespace(name)
	class, registered := r.env.Components[name]
	if !registered {
		class, registered = r.env.Components[short]
	}
	isAnonymousDynamic := node.Name == "dynamic-component" && !registered

	raw, bag, err := r.attributeValues(attributes, isAnonymousDynamic, scope)
	if err != nil {
		return err
	}
	// <x-name {{ $attributes }}> forwards a bag.
	var forwarded []Entry
	if v, ok := ArrayVal(raw).Get(StrKey("attributes")); ok && v.Kind == KindObject {
		if parent, ok := v.Obj.(*attributeBag); ok {
			isAttributes := func(e Entry) bool { return e.Key.String() == "attributes" }
			raw = slices.DeleteFunc(raw, isAttributes)
			bag = slices.DeleteFunc(bag, isAttributes)
			forwarded = parent.entries
			bag = (&attributeBag{entries: bag}).merge(parent.entries, false)
			// The attributes of the tag are appended to those forwarded.
			bag = (&attributeBag{entries: bag}).merge(nil, false)
		}
	}

	if isAnonymousDynamic {
		for _, e := range bag {
			if key := e.Key.String(); !dynamicName.MatchString(key) {
				return NewError(fmt.Sprintf("Invalid attribute name [%s] for component [%s].", key, name))
			}
		}
	}

	variables := Scope{}
	for _, e := range slices.Concat(forwarded, raw) {
		variables[camel(e.Key.String())] = e.Val
	}
	data := maps.Clone(r.env.Shared)
	if data == nil {
		data = Scope{}
	}
	maps.Copy(data, variables)

	// <x-mail::button> is the view "button" unless components.button exists.
	view, found := "", false
	if registered {
		classView, extra, err := class(maps.Clone(variables))
		if err != nil {
			return err
		}
		bag = slices.DeleteFunc(bag, func(e Entry) bool {
			_, consumed := extra[camel(e.Key.String())]
			return consumed
		})
		maps.Copy(data, extra)
		view, found = stripNamespace(classView), classView != ""
	}
	if !found {
		if view, found = r.componentView(short); !found && strings.HasPrefix(name, "mail::") && r.Exists(short) {
			view, found = short, true
		}
		if !found {
			return NewError(fmt.Sprintf("Unable to locate a class or view for component [%s].", name))
		}
	}
	data["attributes"] = bagVal(bag)
	return r.renderComponent(view, data, variables, node.Body, scope, out)
}

// viewComponent renders @component('view', [...]) ... @endcomponent.
func (r *run) viewComponent(node *Node, scope Scope, out *strings.Builder) error {
	view := node.View
	if node.ViewExpr != nil {
		name, err := r.text(node.ViewExpr, scope)
		if err != nil {
			return err
		}
		view = stripNamespace(name)
	}
	passed := Scope{}
	if err := r.merge(passed, node.Data); err != nil {
		return err
	}
	data := maps.Clone(r.env.Shared)
	if data == nil {
		data = Scope{}
	}
	maps.Copy(data, passed)
	return r.renderComponent(view, data, passed, node.Body, scope, out)
}

// slot stores the content of <x-slot> or @slot for the current component.
func (r *run) slot(node *Node, scope Scope) error {
	if r.slots == nil {
		return NewError("A slot is used outside a component")
	}
	name, err := r.name(node, scope)
	if err != nil {
		return err
	}
	if node.Expression != nil { // @slot('name', $value)
		value, err := r.eval(node.Expression, scope)
		if err != nil {
			return err
		}
		r.slots[name] = value
		return nil
	}
	_, attributes, err := r.attributeValues(node.Attributes, false, scope)
	if err != nil {
		return err
	}
	slots := r.slots
	content, err := r.capture(node.Body, scope)
	if err != nil {
		return err
	}
	slots[name] = slotVal(phpTrim(content), attributes)
	return nil
}

// props is @props: it moves the declared attributes out of $attributes into
// variables and gives them their defaults.
func (r *run) props(node *Node, scope Scope) error {
	declared, err := r.eval(node.Expression, scope)
	if err != nil {
		return err
	}
	var names []string
	var defaults []Entry
	for _, e := range declared.Array {
		name := e.Key.String()
		if e.Key.IsInt {
			if name, err = e.Val.ToPHPString(); err != nil {
				return err
			}
		} else {
			defaults = append(defaults, e)
		}
		names = append(names, name, snake(name, "-"))
	}

	unset := func(name string) bool {
		v, ok := scope[name]
		return !ok || v.IsNull()
	}
	var rest []Entry
	if v, ok := scope["attributes"]; ok && v.Kind == KindObject {
		if bag, ok := v.Obj.(*attributeBag); ok {
			for _, e := range bag.entries {
				name := e.Key.String()
				if !slices.Contains(names, name) {
					rest = append(rest, e)
				} else if unset(name) {
					scope[name] = e.Val
				}
			}
		}
	}
	scope["attributes"] = bagVal(rest)
	for _, e := range defaults {
		if unset(e.Key.String()) {
			scope[e.Key.String()] = e.Val
		}
	}
	for _, e := range rest {
		delete(scope, e.Key.String())
	}
	return nil
}

// consume is @aware: it reads attributes of this or an enclosing component.
func (r *run) consume(node *Node, scope Scope) error {
	wanted, err := r.eval(node.Expression, scope)
	if err != nil {
		return err
	}
	for _, e := range wanted.Array {
		name, fallback := e.Key.String(), e.Val
		if e.Key.IsInt {
			if name, err = e.Val.ToPHPString(); err != nil {
				return err
			}
			fallback = NullVal()
		}
		if v, ok := r.aware[name]; ok {
			fallback = v
		}
		scope[name] = fallback
	}
	return nil
}
