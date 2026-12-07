package blade

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Views provides Blade template sources keyed by dotted view name without namespace (e.g. "mail.welcome").
type Views interface {
	Source(name string) (string, bool)
}

// MapViews serves templates held in memory, keyed by view name.
type MapViews map[string]string

// Source implements Views.
func (v MapViews) Source(name string) (string, bool) {
	source, ok := v[name]
	return source, ok
}

// Renderer compiles and evaluates Blade templates for one render session.
type Renderer struct {
	views     Views
	env       Env
	templates map[string]*Template
}

type renderState struct {
	sections map[string]string
	pushes   map[string][]string
	prepends map[string][]string
	depth    int
	once     map[string]bool // ids given to @once and @pushOnce
	onceAt   map[*Node]bool  // the places of those without an id
}

func (s *renderState) has(section string) bool {
	_, ok := s.sections[section]
	return ok
}

// extend adds the content of a section. A view is rendered before its parent,
// so what is already there wins, with the new content in place of @parent.
func (s *renderState) extend(name, content string) {
	if existing, ok := s.sections[name]; ok {
		content = strings.ReplaceAll(existing, parentMarker, content)
	}
	s.sections[name] = content
}

func (s *renderState) content(name string) string {
	return strings.ReplaceAll(s.sections[name], parentMarker, "")
}

const (
	maxDepth      = 64
	maxIterations = 100000
)

var (
	errBreak    = errors.New("@break outside a loop")
	errContinue = errors.New("@continue outside a loop")
)

// NewRenderer creates a Renderer backed by views and env.
func NewRenderer(views Views, env Env) *Renderer {
	return &Renderer{
		views:     views,
		env:       env,
		templates: make(map[string]*Template),
	}
}

// Exists mirrors PHP View::exists.
func (r *Renderer) Exists(view string) bool {
	_, ok := r.views.Source(stripNamespace(view))
	return ok
}

// Render mirrors PHP view($name, $data)->toHtml(). Pass "mail::welcome" or "welcome".
func (r *Renderer) Render(view string, data Scope) (string, error) {
	state := &renderState{
		sections: map[string]string{},
		pushes:   map[string][]string{},
		prepends: map[string][]string{},
		once:     map[string]bool{},
		onceAt:   map[*Node]bool{},
	}
	scope := make(Scope, len(r.env.Shared)+len(data))
	maps.Copy(scope, r.env.Shared)
	maps.Copy(scope, data)
	run := &run{Renderer: r, env: r.env, state: state}
	run.env.state = state
	if _, ok := run.env.Statics["View::exists"]; !ok {
		statics := maps.Clone(run.env.Statics)
		if statics == nil {
			statics = map[string]Func{}
		}
		statics["View::exists"] = func(args []Val) (Val, error) {
			if len(args) == 0 {
				return BoolVal(false), nil
			}
			name, err := args[0].ToPHPString()
			return BoolVal(r.Exists(name)), err
		}
		run.env.Statics = statics
	}
	out, err := run.view(stripNamespace(view), scope)
	return strings.ReplaceAll(out, parentMarker, ""), err
}

// Template returns the compiled view, with the custom directives of the
// Renderer. It reports syntax that cannot be rendered without rendering.
func (r *Renderer) Template(view string) (*Template, error) {
	name := stripNamespace(view)
	if tpl, ok := r.templates[name]; ok {
		return tpl, nil
	}
	source, ok := r.views.Source(name)
	if !ok {
		return nil, NewError(fmt.Sprintf("View [%s] not found.", name))
	}
	tpl, err := CompileWith(source, Options{
		Directives: slices.Collect(maps.Keys(r.env.Directives)),
		Conditions: slices.Collect(maps.Keys(r.env.Conditions)),
	})
	if err != nil {
		return nil, NewError(fmt.Sprintf("%s (view %s)", err.Error(), name))
	}
	r.templates[name] = tpl
	return tpl, nil
}

// run is the state of one Render call.
type run struct {
	*Renderer
	env   Env
	state *renderState
}

func (r *run) view(name string, scope Scope) (string, error) {
	tpl, err := r.Template(name)
	if err != nil {
		return "", err
	}
	if r.state.depth >= maxDepth {
		return "", NewError(fmt.Sprintf("Views are nested too deeply (View: %s)", name))
	}
	r.state.depth++
	imports := r.env.imports
	r.env.imports = tpl.Imports
	defer func() {
		r.state.depth--
		r.env.imports = imports
	}()

	var out strings.Builder
	if err := r.nodes(tpl.Nodes, scope, &out); err != nil {
		return "", wrap(err, name)
	}
	if tpl.Extends != "" || tpl.ExtendsExpr != nil {
		parent := tpl.Extends
		if tpl.ExtendsExpr != nil {
			if parent, err = r.text(tpl.ExtendsExpr, scope); err != nil {
				return "", wrap(err, name)
			}
			parent = stripNamespace(parent)
		}
		if err := r.merge(scope, tpl.ExtendsData); err != nil {
			return "", wrap(err, name)
		}
		out.WriteByte('\n')
		parentOut, err := r.view(parent, scope)
		if err != nil {
			return "", err
		}
		out.WriteString(parentOut)
	}
	// PhpEngine::get returns ltrim(ob_get_clean()) for every view, including included ones.
	return strings.TrimLeft(out.String(), " \t\n\r\x00\x0b"), nil
}

func wrap(err error, view string) error {
	return &BladeError{Message: fmt.Sprintf("%s (View: %s)", err.Error(), view), Err: err}
}

func (r *run) eval(e *Expr, scope Scope) (Val, error) { return e.Eval(scope, r.env) }

func (r *run) text(e *Expr, scope Scope) (string, error) {
	v, err := r.eval(e, scope)
	if err != nil {
		return "", err
	}
	return v.ToPHPString()
}

func (r *run) escaped(e *Expr, scope Scope) (string, error) {
	v, err := r.eval(e, scope)
	if err != nil {
		return "", err
	}
	return escapeValue(v, r.env)
}

func (r *run) capture(nodes []Node, scope Scope) (string, error) {
	var out strings.Builder
	err := r.nodes(nodes, scope, &out)
	return out.String(), err
}

// merge adds the entries of an array expression to scope.
func (r *run) merge(scope Scope, data *Expr) error {
	if data == nil {
		return nil
	}
	val, err := r.eval(data, scope)
	if err != nil {
		return err
	}
	if val.Kind != KindArray {
		return NewError("view data must be an array")
	}
	for _, entry := range val.Array {
		scope[entry.Key.String()] = entry.Val
	}
	return nil
}

// first reports whether a @once block has not run yet, and marks it as run.
func (r *run) first(node *Node, scope Scope) (bool, error) {
	if node.ID == nil {
		seen := r.state.onceAt[node]
		r.state.onceAt[node] = true
		return !seen, nil
	}
	id, err := r.text(node.ID, scope)
	if err != nil {
		return false, err
	}
	seen := r.state.once[id]
	r.state.once[id] = true
	return !seen, nil
}

// name returns the literal or computed name of a section or stack.
func (r *run) name(node *Node, scope Scope) (string, error) {
	if node.NameExpr != nil {
		return r.text(node.NameExpr, scope)
	}
	return node.Name, nil
}

func (r *run) nodes(nodes []Node, scope Scope, out *strings.Builder) error {
	for i := range nodes {
		if err := r.node(&nodes[i], scope, out); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) node(node *Node, scope Scope, out *strings.Builder) error {
	switch node.Kind {
	case NodeText:
		out.WriteString(node.Text)

	case NodeEcho:
		var text string
		var err error
		if node.Raw {
			text, err = r.text(node.Expression, scope)
		} else {
			text, err = r.escaped(node.Expression, scope)
		}
		if err != nil {
			return err
		}
		out.WriteString(text)

	case NodeIf:
		for _, branch := range node.Branches {
			val, err := r.eval(branch.Condition, scope)
			if err != nil {
				return err
			}
			if val.IsTruthy() {
				return r.nodes(branch.Body, scope, out)
			}
		}
		if node.HasElse {
			return r.nodes(node.Otherwise, scope, out)
		}

	case NodeForeach:
		return r.foreach(node, scope, out)

	case NodeFor:
		for _, e := range node.Args {
			if _, err := r.eval(e, scope); err != nil {
				return err
			}
		}
		for n := 0; ; n++ {
			if n >= maxIterations {
				return NewError("@for ran too long")
			}
			if node.Expression != nil {
				cond, err := r.eval(node.Expression, scope)
				if err != nil {
					return err
				}
				if !cond.IsTruthy() {
					break
				}
			}
			if err := r.nodes(node.Body, scope, out); errors.Is(err, errBreak) {
				break
			} else if err != nil && !errors.Is(err, errContinue) {
				return err
			}
			for _, e := range node.Step {
				if _, err := r.eval(e, scope); err != nil {
					return err
				}
			}
		}

	case NodeBreak, NodeContinue:
		if node.Expression != nil {
			cond, err := r.eval(node.Expression, scope)
			if err != nil || !cond.IsTruthy() {
				return err
			}
		}
		if node.Kind == NodeBreak {
			return errBreak
		}
		return errContinue

	case NodeStatements:
		for _, statement := range node.Statements {
			if statement.Expr == nil { // use
				continue
			}
			if statement.Echo {
				text, err := r.text(statement.Expr, scope)
				if err != nil {
					return err
				}
				out.WriteString(text)
			} else if _, err := r.eval(statement.Expr, scope); err != nil {
				return err
			}
		}

	case NodeInclude:
		view := node.View
		if node.ViewExpr != nil {
			name, err := r.text(node.ViewExpr, scope)
			if err != nil {
				return err
			}
			view = stripNamespace(name)
		}
		if node.IfExists && !r.Exists(view) {
			return nil
		}
		included := maps.Clone(scope)
		if err := r.merge(included, node.Data); err != nil {
			return err
		}
		rendered, err := r.view(view, included)
		if err != nil {
			return err
		}
		out.WriteString(rendered)

	case NodeComponent:
		return r.component(node, scope, out)

	case NodeSection:
		name, err := r.name(node, scope)
		if err != nil {
			return err
		}
		var content string
		if node.Expression != nil {
			content, err = r.escaped(node.Expression, scope)
		} else {
			content, err = r.capture(node.Body, scope)
		}
		if err != nil {
			return err
		}
		switch node.Mode {
		case SectionOverwrite:
			r.state.sections[name] = content
		case SectionAppend:
			r.state.sections[name] += content
		default:
			r.state.extend(name, content)
		}
		if node.Show {
			out.WriteString(r.state.content(name))
		}

	case NodeYield:
		name, err := r.name(node, scope)
		if err != nil {
			return err
		}
		if r.state.has(name) {
			out.WriteString(r.state.content(name))
		} else if node.Expression != nil {
			text, err := r.escaped(node.Expression, scope)
			if err != nil {
				return err
			}
			out.WriteString(text)
		}

	case NodeOnce:
		run, err := r.first(node, scope)
		if err != nil || !run {
			return err
		}
		return r.nodes(node.Body, scope, out)

	case NodePush:
		if node.Once {
			if run, err := r.first(node, scope); err != nil || !run {
				return err
			}
		}
		name, err := r.name(node, scope)
		if err != nil {
			return err
		}
		var content string
		if node.Expression != nil {
			content, err = r.text(node.Expression, scope)
		} else {
			content, err = r.capture(node.Body, scope)
		}
		if err != nil {
			return err
		}
		if node.Prepend {
			r.state.prepends[name] = append([]string{content}, r.state.prepends[name]...)
		} else {
			r.state.pushes[name] = append(r.state.pushes[name], content)
		}

	case NodeStack:
		name, err := r.name(node, scope)
		if err != nil {
			return err
		}
		out.WriteString(strings.Join(r.state.prepends[name], ""))
		out.WriteString(strings.Join(r.state.pushes[name], ""))

	case NodeDirective:
		fn, ok := r.env.Directives[node.Name]
		if !ok {
			return NewError(fmt.Sprintf("Undefined directive @%s", node.Name))
		}
		args, err := evalAll(node.Args, scope, r.env)
		if err != nil {
			return err
		}
		val, err := fn(args)
		if err != nil {
			return err
		}
		text, err := val.ToPHPString()
		if err != nil {
			return err
		}
		out.WriteString(text)

	case NodeInject:
		service, err := r.text(node.Expression, scope)
		if err != nil {
			return err
		}
		service = strings.TrimLeft(service, "\\")
		val, ok := r.env.Services[service]
		if !ok {
			val, ok = r.env.Services[service[strings.LastIndex(service, "\\")+1:]]
		}
		if !ok {
			return NewError(fmt.Sprintf("Target class [%s] does not exist.", service))
		}
		scope[node.Name] = val

	case NodeClass:
		val, err := r.eval(node.Expression, scope)
		if err != nil {
			return err
		}
		entries, ok := entriesOf(val)
		if !ok {
			entries = []Entry{{Key: IntKey(0), Val: val}}
		}
		var classes []string
		for _, entry := range entries {
			class := entry.Key.String()
			if entry.Key.IsInt {
				if class, err = entry.Val.ToPHPString(); err != nil {
					return err
				}
			} else if !entry.Val.IsTruthy() {
				continue
			}
			classes = append(classes, class)
		}
		out.WriteString(`class="` + Escape(strings.Join(classes, " ")) + `"`)
	}
	return nil
}

func (r *run) foreach(node *Node, scope Scope, out *strings.Builder) error {
	val, err := r.eval(node.Iterable, scope)
	if err != nil {
		return err
	}
	entries, ok := entriesOf(val)
	if !ok {
		return NewError("foreach() argument must be of type array|object")
	}
	if len(entries) == 0 {
		if node.HasElse {
			return r.nodes(node.Otherwise, scope, out)
		}
		return nil
	}

	outer, nested := scope["loop"]
	depth := int64(1)
	if nested {
		if d, ok := outer.Get(StrKey("depth")); ok {
			depth = d.Int + 1
		}
	}
	defer func() {
		if nested {
			scope["loop"] = outer
		} else {
			delete(scope, "loop")
		}
	}()

	count := int64(len(entries))
	for i, entry := range entries {
		n := int64(i)
		field := func(name string, v Val) Entry { return Entry{Key: StrKey(name), Val: v} }
		scope["loop"] = ArrayVal([]Entry{
			field("index", IntVal(n)), field("iteration", IntVal(n+1)), field("remaining", IntVal(count-n-1)),
			field("count", IntVal(count)), field("first", BoolVal(n == 0)), field("last", BoolVal(n == count-1)),
			field("even", BoolVal((n+1)%2 == 0)), field("odd", BoolVal(n%2 == 0)), field("depth", IntVal(depth)),
			field("parent", outer),
		})
		if node.HasKeyVar {
			scope[node.KeyVar] = keyToVal(entry.Key)
		}
		if node.Destructure == nil {
			scope[node.ValueVar] = entry.Val
		} else if err := destructure(scope, node.Destructure, entry.Val); err != nil {
			return err
		}
		if err := r.nodes(node.Body, scope, out); errors.Is(err, errBreak) {
			break
		} else if err != nil && !errors.Is(err, errContinue) {
			return err
		}
	}
	return nil
}

func destructure(scope Scope, bindings []Binding, value Val) error {
	for _, b := range bindings {
		var item Val
		var ok bool
		switch value.Kind {
		case KindArray:
			item, ok = value.Get(b.Key)
		case KindObject:
			item, ok = value.Obj.Property(b.Key.String())
		default:
			return NewError("Cannot destructure a value of type " + typeName(value))
		}
		if !ok {
			return NewError("Undefined array key " + quoteKey(b.Key))
		}
		scope[b.Var] = item
	}
	return nil
}

// component renders an anonymous component: the view components.<name>, which
// sees the shared variables, the attributes and $slot.
func (r *run) component(node *Node, scope Scope, out *strings.Builder) error {
	view := "components." + node.Name
	if !r.Exists(view) && r.Exists(view+".index") {
		view += ".index"
	}
	data := make(Scope, len(r.env.Shared)+len(node.Attributes)+1)
	maps.Copy(data, r.env.Shared)
	for _, attr := range node.Attributes {
		var val Val
		var err error
		if attr.Expr != nil {
			val, err = r.eval(attr.Expr, scope)
		} else {
			var text string
			text, err = r.capture(attr.Value, scope)
			val = StrVal(text)
		}
		if err != nil {
			return err
		}
		data[camelCase(attr.Name)] = val
	}
	slot, err := r.capture(node.Body, scope)
	if err != nil {
		return err
	}
	data["slot"] = HTMLVal(strings.TrimSpace(slot))
	rendered, err := r.view(view, data)
	if err != nil {
		return err
	}
	out.WriteString(rendered)
	return nil
}

func camelCase(name string) string {
	parts := strings.Split(name, "-")
	for i := 1; i < len(parts); i++ {
		parts[i] = upperFirst(parts[i])
	}
	return strings.Join(parts, "")
}

func keyToVal(k Key) Val {
	if k.IsInt {
		return IntVal(k.Int)
	}
	return StrVal(k.Str)
}
