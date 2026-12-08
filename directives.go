package blade

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ---- conditions of @auth, @env, @can and friends ----

func literal(v Val) *Expr { return &Expr{Kind: ExprLit, Lit: v} }

func not(e *Expr) *Expr { return &Expr{Kind: ExprNot, Left: e} }

func callExpr(name string, args ...*Expr) *Expr { return &Expr{Kind: ExprCall, Name: name, Args: args} }

func method(on *Expr, name string, args ...*Expr) *Expr {
	return &Expr{Kind: ExprMethod, Left: on, Method: name, Args: args}
}

// builtinCondition returns the condition behind a directive such as @auth,
// which @elseauth and so on repeat.
func builtinCondition(name string, args []*Expr) (*Expr, bool, error) {
	switch name {
	case "auth", "guest":
		auth := callExpr("auth")
		if len(args) > 0 {
			auth = method(auth, "guard", args[0])
		}
		cond := method(auth, "check")
		if name == "guest" {
			cond = not(cond)
		}
		return cond, true, nil
	case "env":
		if len(args) == 0 {
			return nil, true, NewError("@env needs an environment name")
		}
		return callExpr("__environment", args...), true, nil
	case "production":
		return callExpr("__environment", literal(StrVal("production"))), true, nil
	case "can", "cannot", "canany":
		if len(args) == 0 {
			return nil, true, NewError("@" + name + " needs an ability")
		}
		switch name {
		case "can":
			return callExpr("can", args...), true, nil
		case "cannot":
			return not(callExpr("can", args...)), true, nil
		}
		return callExpr("__canany", args...), true, nil
	}
	return nil, false, nil
}

func environment(args []Val, env Env) (Val, error) {
	current := env.Environment
	if current == "" {
		current = "production"
	}
	names, err := stringList(args)
	return BoolVal(slices.Contains(names, current)), err
}

func canAny(args []Val, env Env) (Val, error) {
	abilities := []Val{args[0]}
	if entries, ok := entriesOf(args[0]); ok {
		abilities = arrayValues(ArrayVal(entries))
	}
	for _, ability := range abilities {
		allowed, err := callFunction("can", append([]Val{ability}, args[1:]...), env)
		if err != nil || allowed.IsTruthy() {
			return BoolVal(allowed.IsTruthy()), err
		}
	}
	return BoolVal(false), nil
}

// sectionHasContent is the test of @hasSection and @sectionMissing.
func sectionHasContent(args []Val, env Env) (Val, error) {
	name, err := args[0].ToPHPString()
	if err != nil || env.state == nil {
		return BoolVal(false), err
	}
	content := phpTrim(env.state.content(name))
	return BoolVal(content != "" && content != "0"), nil
}

func stackHasContent(args []Val, env Env) (Val, error) {
	name, err := args[0].ToPHPString()
	if err != nil || env.state == nil {
		return BoolVal(false), err
	}
	return BoolVal(len(env.state.pushes[name]) > 0 || len(env.state.prepends[name]) > 0), nil
}

func addDirectiveHelpers(functions, statics map[string]builtin) {
	functions["__environment"] = builtin{1, environment}
	functions["__canany"] = builtin{1, canAny}
	functions["__section"] = builtin{1, sectionHasContent}
	functions["__stack"] = builtin{1, stackHasContent}
	statics["Arr::toCssClasses"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		s, err := cssClasses(args[0])
		return StrVal(s), err
	}}
	statics["Arr::toCssStyles"] = builtin{1, func(args []Val, _ Env) (Val, error) {
		s, err := cssStyles(args[0])
		return StrVal(s), err
	}}
}

// ---- compiling ----

// addUse is @use('App\Models\User', 'Alias'), @use('App\{A, B}') and the
// `function` and `const` forms.
func (c *compiler) addUse(args string) error {
	text := strings.TrimSpace(args)
	kind := ""
	text = strings.Trim(text, `'"`)
	for _, modifier := range []string{"function ", "const "} {
		if rest, ok := strings.CutPrefix(text, modifier); ok {
			kind, text = modifier, strings.TrimSpace(rest)
		}
	}
	unquote := func(s string) string { return strings.Trim(strings.TrimSpace(s), `'"\`) }
	add := func(class, alias string) {
		if name, as, ok := strings.Cut(class, " as "); ok {
			class, alias = strings.TrimSpace(name), strings.TrimSpace(as)
		}
		if alias == "" {
			alias = class[strings.LastIndex(class, "\\")+1:]
		}
		c.addImport(kind+alias, class)
	}
	if prefix, group, ok := strings.Cut(text, "{"); ok {
		names, _, ok := strings.Cut(group, "}")
		if !ok {
			return NewError("Unclosed group in @use")
		}
		for _, name := range strings.Split(names, ",") {
			if name = strings.TrimSpace(name); name != "" {
				add(unquote(prefix)+`\`+name, "")
			}
		}
		return nil
	}
	class, alias, _ := strings.Cut(text, ",")
	add(unquote(class), unquote(alias))
	return nil
}

func (c *compiler) switchBlock(nodes *[]Node, subject *Expr) error {
	node := Node{Kind: NodeSwitch, Expression: subject}
	c.flush(nodes)
	// Only white space can come before the first @case.
	_, end, err := c.until("@switch", "case", "default", "endswitch")
	for err == nil && end.name != "endswitch" {
		var branch IfBranch
		if end.name == "case" {
			if branch.Condition, err = Parse(end.args); err != nil {
				return err
			}
		}
		branch.Body, end, err = c.until("@switch", "case", "default", "endswitch")
		node.Branches = append(node.Branches, branch)
	}
	if err != nil {
		return err
	}
	*nodes = append(*nodes, node)
	return nil
}

func (c *compiler) errorBlock(nodes *[]Node, list []*Expr) error {
	node := Node{Kind: NodeError, Expression: list[0]}
	if len(list) > 1 {
		node.Data = list[1]
	}
	c.flush(nodes)
	body, end, err := c.until("@error", "enderror", "else")
	if err != nil {
		return err
	}
	node.Body = body
	if end.name == "else" {
		if node.Otherwise, _, err = c.until("@error", "enderror", "endif"); err != nil {
			return err
		}
	}
	*nodes = append(*nodes, node)
	return nil
}

// pushIf is @pushIf ... @elsePushIf ... @elsePush ... @endPushIf.
func (c *compiler) pushIf(nodes *[]Node, list []*Expr) error {
	c.flush(nodes)
	node := Node{Kind: NodeIf}
	var cond *Expr
	for {
		push := Node{Kind: NodePush}
		stack := list[0]
		cond = nil
		if len(list) > 1 {
			cond, stack = list[0], list[1]
		}
		if s, ok := literalString(stack); ok {
			push.Name = s
		} else {
			push.NameExpr = stack
		}
		body, end, err := c.until("@pushIf", "endpushif", "elsepushif", "elsepush")
		if err != nil {
			return err
		}
		push.Body = body
		if cond != nil {
			node.Branches = append(node.Branches, IfBranch{Condition: cond, Body: []Node{push}})
		} else {
			node.Otherwise, node.HasElse = []Node{push}, true
		}
		if end.name == "endpushif" {
			*nodes = append(*nodes, node)
			return nil
		}
		if list, err = parseList(end.args); err != nil {
			return err
		}
		if len(list) == 0 {
			return NewError("@" + end.name + " needs a stack name")
		}
	}
}

// viewDirective compiles @component, @slot, @each, @includeFirst and
// @includeIsolated, which name views or slots.
func (c *compiler) viewDirective(nodes *[]Node, lower string, list []*Expr) error {
	optional := func(i int) *Expr {
		if i < len(list) {
			return list[i]
		}
		return nil
	}
	viewName := func(node *Node, e *Expr) {
		if s, ok := literalString(e); ok {
			node.View = stripNamespace(s)
		} else {
			node.ViewExpr = e
		}
	}
	var node Node
	switch lower {
	case "component":
		node = Node{Kind: NodeViewComponent, Data: optional(1)}
		viewName(&node, list[0])
		c.flush(nodes)
		body, _, err := c.until("@component", "endcomponent")
		if err != nil {
			return err
		}
		node.Body = body
	case "slot":
		node = Node{Kind: NodeSlot, Expression: optional(1)}
		if s, ok := literalString(list[0]); ok {
			node.Name = s
		} else {
			node.NameExpr = list[0]
		}
		if node.Expression == nil {
			c.flush(nodes)
			body, _, err := c.until("@slot", "endslot")
			if err != nil {
				return err
			}
			node.Body = body
		}
	case "each":
		if len(list) < 3 {
			return NewError("@each needs a view, data and a variable name")
		}
		node = Node{Kind: NodeEach, Args: list}
	case "includefirst":
		node = Node{Kind: NodeInclude, ViewExpr: list[0], Data: optional(1), First: true}
	case "includeisolated":
		node = Node{Kind: NodeInclude, Data: optional(1), Isolated: true}
		viewName(&node, list[0])
	}
	c.flush(nodes)
	*nodes = append(*nodes, node)
	return nil
}

// ---- rendering ----

func (r *run) switchNode(node *Node, scope Scope, out *strings.Builder) error {
	subject, err := r.eval(node.Expression, scope)
	if err != nil {
		return err
	}
	start := -1
	for i, branch := range node.Branches {
		if branch.Condition == nil {
			continue
		}
		v, err := r.eval(branch.Condition, scope)
		if err != nil {
			return err
		}
		if subject.LooseEq(v) {
			start = i
			break
		}
	}
	if start < 0 {
		start = slices.IndexFunc(node.Branches, func(b IfBranch) bool { return b.Condition == nil })
	}
	for i := start; i >= 0 && i < len(node.Branches); i++ {
		err := r.nodes(node.Branches[i].Body, scope, out)
		if errors.Is(err, errBreak) || errors.Is(err, errContinue) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *run) whileNode(node *Node, scope Scope, out *strings.Builder) error {
	for n := 0; ; n++ {
		if n >= maxIterations {
			return NewError("@while ran too long")
		}
		cond, err := r.eval(node.Expression, scope)
		if err != nil || !cond.IsTruthy() {
			return err
		}
		if err := r.nodes(node.Body, scope, out); errors.Is(err, errBreak) {
			return nil
		} else if err != nil && !errors.Is(err, errContinue) {
			return err
		}
	}
}

// each is @each('view', data, 'variable', 'empty view or raw|text').
func (r *run) each(node *Node, scope Scope, out *strings.Builder) error {
	args, err := evalAll(node.Args, scope, r.env)
	if err != nil {
		return err
	}
	view, err := args[0].ToPHPString()
	if err != nil {
		return err
	}
	variable, err := args[2].ToPHPString()
	if err != nil {
		return err
	}
	render := func(name string, data Scope) error {
		isolated := maps.Clone(r.env.Shared)
		if isolated == nil {
			isolated = Scope{}
		}
		maps.Copy(isolated, data)
		rendered, err := r.view(stripNamespace(name), isolated)
		out.WriteString(rendered)
		return err
	}
	if entries, _ := entriesOf(args[1]); len(entries) > 0 {
		for _, e := range entries {
			if err := render(view, Scope{"key": keyToVal(e.Key), variable: e.Val}); err != nil {
				return err
			}
		}
		return nil
	}
	if len(args) < 4 {
		return nil
	}
	empty, err := args[3].ToPHPString()
	if err != nil {
		return err
	}
	if text, ok := strings.CutPrefix(empty, "raw|"); ok {
		out.WriteString(text)
		return nil
	}
	return render(empty, nil)
}

// withVariable renders nodes with a variable set, restoring what it held.
func (r *run) withVariable(name string, value Val, nodes []Node, scope Scope, out *strings.Builder) error {
	previous, had := scope[name]
	scope[name] = value
	err := r.nodes(nodes, scope, out)
	if had {
		scope[name] = previous
	} else {
		delete(scope, name)
	}
	return err
}

// errorNode is @error('field', 'bag') ... @else ... @enderror.
func (r *run) errorNode(node *Node, scope Scope, out *strings.Builder) error {
	field, err := r.eval(node.Expression, scope)
	if err != nil {
		return err
	}
	bag, ok := scope["errors"]
	if !ok || bag.IsNull() {
		return r.nodes(node.Otherwise, scope, out)
	}
	if bag.Kind != KindObject {
		return NewError("$errors must be an error bag; see ErrorBag")
	}
	methods, ok := bag.Obj.(Methods)
	if !ok {
		return NewError("$errors must be an error bag; see ErrorBag")
	}
	if node.Data != nil {
		name, err := r.eval(node.Data, scope)
		if err != nil {
			return err
		}
		named, err := methods.Call("getBag", []Val{name})
		if err != nil {
			return err
		}
		if methods, ok = named.Obj.(Methods); !ok {
			return NewError("getBag() must return an error bag")
		}
	}
	has, err := methods.Call("has", []Val{field})
	if err != nil {
		return err
	}
	if !has.IsTruthy() {
		return r.nodes(node.Otherwise, scope, out)
	}
	message, err := methods.Call("first", []Val{field})
	if err != nil {
		return err
	}
	return r.withVariable("message", message, node.Body, scope, out)
}

// sessionNode is @session('key') ... @endsession and @context, through the
// session() or context() function of the program.
func (r *run) sessionNode(node *Node, scope Scope, out *strings.Builder) error {
	key, err := r.eval(node.Expression, scope)
	if err != nil {
		return err
	}
	session, err := callFunction(node.Name, nil, r.env)
	if err != nil {
		return err
	}
	var methods Methods
	if session.Kind == KindObject {
		methods, _ = session.Obj.(Methods)
	}
	if methods == nil {
		return NewError(fmt.Sprintf("@%s needs %s() to return an object with has and get", node.Name, node.Name))
	}
	has, err := methods.Call("has", []Val{key})
	if err != nil || !has.IsTruthy() {
		return err
	}
	value, err := methods.Call("get", []Val{key})
	if err != nil {
		return err
	}
	return r.withVariable("value", value, node.Body, scope, out)
}

func (r *run) include(node *Node, scope Scope, out *strings.Builder) error {
	view := node.View
	switch {
	case node.First:
		names, err := r.eval(node.ViewExpr, scope)
		if err != nil {
			return err
		}
		list, err := stringList([]Val{names})
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, r.Exists)
		if i < 0 {
			return NewError(fmt.Sprintf("None of the views %v exist.", list))
		}
		view = stripNamespace(list[i])
	case node.ViewExpr != nil:
		name, err := r.text(node.ViewExpr, scope)
		if err != nil {
			return err
		}
		view = stripNamespace(name)
	}
	if node.IfExists && !r.Exists(view) {
		return nil
	}
	var included Scope
	if node.Isolated {
		included = maps.Clone(r.env.Shared)
	} else {
		included = maps.Clone(scope)
	}
	if included == nil {
		included = Scope{}
	}
	if err := r.merge(included, node.Data); err != nil {
		return err
	}
	slots := r.slots
	r.slots = nil
	rendered, err := r.view(view, included)
	r.slots = slots
	if err != nil {
		return err
	}
	out.WriteString(rendered)
	return nil
}
