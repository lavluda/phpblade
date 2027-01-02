package blade

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// StatementKind identifies a PHP statement.
type StatementKind uint8

const (
	StatementExpression StatementKind = iota
	StatementEcho
	StatementUse
	StatementIf
	StatementForeach
	StatementFor
	StatementWhile
	StatementSwitch
	StatementReturn
	StatementBreak
	StatementContinue
	StatementUnset
)

// Statement is one PHP statement from @php, <?php ?> or the body of a closure.
type Statement struct {
	Echo bool
	Expr *Expr  // the expression, echoed value, condition, iterable, subject or result
	Use  string // class imported by a `use` statement
	As   string // the name it is imported as

	Kind        StatementKind
	Body        []Statement // loops and the first branch of if
	ElseIf      []Case      // elseif branches
	Else        []Statement
	Cases       []Case // switch; a nil Match is default
	Init, Step  []*Expr
	KeyVar      string
	ValueVar    string
	Destructure []Binding
}

// Case is a condition or switch value with its statements.
type Case struct {
	Match *Expr
	Body  []Statement
}

// ParseStatements parses the PHP of @php and <?php ?>: expressions,
// assignments, echo, use, unset and the if, foreach, for, while and switch
// structures. A helper declared as
// `if (! function_exists('f')) { function f() {...} }` is left out: the program
// provides f.
func ParseStatements(source string) ([]Statement, error) {
	tokens, err := lex(dropGuardedFunctions(source))
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens, source: source}
	statements, err := p.statementsUntil()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, p.err("unexpected `" + p.tokens[p.pos].str + "`")
	}
	return statements, nil
}

// peekWord reports whether the next token is one of the words or operators.
func (p *parser) peekWord(words ...string) bool {
	tok, ok := p.peek()
	if !ok || (tok.kind != tokIdent && tok.kind != tokOp) {
		return false
	}
	return slices.Contains(words, strings.ToLower(tok.str))
}

func (p *parser) eatWord(word string) bool {
	if p.peekWord(word) {
		p.pos++
		return true
	}
	return false
}

// statementsUntil parses statements up to the end or one of the terminators,
// which it does not consume.
func (p *parser) statementsUntil(terminators ...string) ([]Statement, error) {
	var out []Statement
	for p.pos < len(p.tokens) && !p.peekWord(terminators...) && !p.peekWord("}") {
		statements, err := p.statement()
		if err != nil {
			return nil, err
		}
		out = append(out, statements...)
	}
	return out, nil
}

// block parses `{ ... }` or a single statement.
func (p *parser) block() ([]Statement, error) {
	if p.eatOp("{") {
		out, err := p.statementsUntil()
		if err != nil {
			return nil, err
		}
		return out, p.expectOp("}")
	}
	return p.statement()
}

// loopBody parses the body of a loop in brace or `: ... endword;` form.
func (p *parser) loopBody(endword string) ([]Statement, error) {
	if !p.eatOp(":") {
		return p.block()
	}
	body, err := p.statementsUntil(endword)
	if err != nil {
		return nil, err
	}
	if !p.eatWord(endword) {
		return nil, p.err("missing " + endword)
	}
	p.eatOp(";")
	return body, nil
}

func (p *parser) condition() (*Expr, error) {
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	cond, err := p.expression(0)
	if err != nil {
		return nil, err
	}
	return cond, p.expectOp(")")
}

func (p *parser) end() error {
	if p.pos >= len(p.tokens) || p.eatOp(";") || p.peekWord("}") {
		return nil
	}
	return p.err("a `;` is missing, or this PHP is not supported")
}

func (p *parser) statement() ([]Statement, error) {
	leave, err := p.enter()
	if err != nil {
		return nil, err
	}
	defer leave()
	if p.eatOp(";") {
		return nil, nil
	}
	if p.peekWord("{") {
		return p.block()
	}
	one := func(s Statement) ([]Statement, error) { return []Statement{s}, nil }
	tok, _ := p.peek()
	word := ""
	if tok.kind == tokIdent {
		word = strings.ToLower(tok.str)
	}
	switch word {
	case "use":
		p.pos++
		return p.imports()
	case "echo", "print":
		p.pos++
		var out []Statement
		for {
			expr, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			out = append(out, Statement{Kind: StatementEcho, Echo: true, Expr: expr})
			if !p.eatOp(",") {
				return out, p.end()
			}
		}
	case "if":
		p.pos++
		return p.ifStatement()
	case "foreach":
		p.pos++
		return p.foreachStatement()
	case "for":
		p.pos++
		return p.forStatement()
	case "while":
		p.pos++
		cond, err := p.condition()
		if err != nil {
			return nil, err
		}
		body, err := p.loopBody("endwhile")
		if err != nil {
			return nil, err
		}
		return one(Statement{Kind: StatementWhile, Expr: cond, Body: body})
	case "switch":
		p.pos++
		return p.switchStatement()
	case "return":
		p.pos++
		s := Statement{Kind: StatementReturn}
		if p.pos < len(p.tokens) && !p.peekWord(";", "}") {
			expr, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			s.Expr = expr
		}
		return []Statement{s}, p.end()
	case "break", "continue":
		p.pos++
		s := Statement{Kind: StatementBreak}
		if word == "continue" {
			s.Kind = StatementContinue
		}
		return []Statement{s}, p.end()
	case "unset":
		p.pos++
		if err := p.expectOp("("); err != nil {
			return nil, err
		}
		args, err := p.arguments()
		if err != nil {
			return nil, err
		}
		var out []Statement
		for _, arg := range args {
			if arg.Kind != ExprVar && arg.Kind != ExprIndex {
				return nil, p.err("only variables and array keys can be unset")
			}
			out = append(out, Statement{Kind: StatementUnset, Expr: arg})
		}
		return out, p.end()
	}
	expr, err := p.expression(0)
	if err != nil {
		return nil, err
	}
	expr.markUnused()
	return []Statement{{Expr: expr}}, p.end()
}

func (p *parser) ifStatement() ([]Statement, error) {
	s := Statement{Kind: StatementIf}
	var err error
	if s.Expr, err = p.condition(); err != nil {
		return nil, err
	}
	alternative := p.eatOp(":")
	body := func() ([]Statement, error) {
		if alternative {
			return p.statementsUntil("elseif", "else", "endif")
		}
		return p.block()
	}
	if s.Body, err = body(); err != nil {
		return nil, err
	}
	for {
		elseIf := p.eatWord("elseif")
		if !elseIf && p.eatWord("else") {
			if !p.eatWord("if") {
				if alternative {
					p.eatOp(":")
				}
				if s.Else, err = body(); err != nil {
					return nil, err
				}
				break
			}
			elseIf = true
		}
		if !elseIf {
			break
		}
		cond, err := p.condition()
		if err != nil {
			return nil, err
		}
		if alternative {
			p.eatOp(":")
		}
		branch, err := body()
		if err != nil {
			return nil, err
		}
		s.ElseIf = append(s.ElseIf, Case{Match: cond, Body: branch})
	}
	if alternative {
		if !p.eatWord("endif") {
			return nil, p.err("missing endif")
		}
		p.eatOp(";")
	}
	return []Statement{s}, nil
}

// enclosed returns the tokens between "(" and its ")".
func (p *parser) enclosed() ([]token, error) {
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	start, depth := p.pos, 1
	for ; p.pos < len(p.tokens); p.pos++ {
		if tok := p.tokens[p.pos]; tok.kind == tokOp {
			switch tok.str {
			case "(":
				depth++
			case ")":
				depth--
				if depth == 0 {
					p.pos++
					return p.tokens[start : p.pos-1], nil
				}
			}
		}
	}
	return nil, p.err("unbalanced parentheses")
}

func (p *parser) foreachStatement() ([]Statement, error) {
	inner, err := p.enclosed()
	if err != nil {
		return nil, err
	}
	s := Statement{Kind: StatementForeach}
	var hasKey bool
	if s.Expr, s.KeyVar, hasKey, s.ValueVar, s.Destructure, err = foreachTokens(inner, p.source); err != nil {
		return nil, err
	}
	if !hasKey {
		s.KeyVar = ""
	}
	if s.Body, err = p.loopBody("endforeach"); err != nil {
		return nil, err
	}
	return []Statement{s}, nil
}

func (p *parser) forStatement() ([]Statement, error) {
	inner, err := p.enclosed()
	if err != nil {
		return nil, err
	}
	parts, err := forParts(inner, p.source)
	if err != nil {
		return nil, err
	}
	s := Statement{Kind: StatementFor, Init: parts[0], Step: parts[2]}
	if len(parts[1]) > 0 {
		s.Expr = parts[1][len(parts[1])-1]
	}
	if s.Body, err = p.loopBody("endfor"); err != nil {
		return nil, err
	}
	return []Statement{s}, nil
}

// forParts splits the three comma separated lists of a for loop.
func forParts(tokens []token, source string) ([3][]*Expr, error) {
	var parts [3][]*Expr
	p := &parser{tokens: tokens, source: source}
	part := 0
	for p.pos < len(p.tokens) {
		if p.eatOp(";") {
			part++
			if part > 2 {
				return parts, p.err("a for loop has three parts")
			}
			continue
		}
		expr, err := p.expression(0)
		if err != nil {
			return parts, err
		}
		parts[part] = append(parts[part], expr)
		p.eatOp(",")
	}
	if part != 2 {
		return parts, p.err("a for loop has three parts")
	}
	return parts, nil
}

func (p *parser) switchStatement() ([]Statement, error) {
	s := Statement{Kind: StatementSwitch}
	var err error
	if s.Expr, err = p.condition(); err != nil {
		return nil, err
	}
	alternative := !p.eatOp("{")
	if alternative && !p.eatOp(":") {
		return nil, p.err("switch needs a body")
	}
	for {
		var c Case
		switch {
		case p.eatWord("case"):
			if c.Match, err = p.expression(0); err != nil {
				return nil, err
			}
		case p.eatWord("default"):
		default:
			if alternative && p.eatWord("endswitch") {
				p.eatOp(";")
			} else if err := p.expectOp("}"); err != nil {
				return nil, err
			}
			return []Statement{s}, nil
		}
		if !p.eatOp(":") && !p.eatOp(";") {
			return nil, p.err("a case needs a `:`")
		}
		if c.Body, err = p.statementsUntil("case", "default", "endswitch"); err != nil {
			return nil, err
		}
		s.Cases = append(s.Cases, c)
	}
}

// imports parses what follows `use`: `A\B [as C], D\E;`.
func (p *parser) imports() ([]Statement, error) {
	var out []Statement
	kind := ""
	if p.peekWord("function", "const") {
		kind = strings.ToLower(p.tokens[p.pos].str) + " "
		p.pos++
	}
	for {
		class, err := p.next()
		if err != nil || class.kind != tokIdent {
			return nil, p.err("`use` needs a class name")
		}
		full := strings.TrimLeft(class.str, "\\")
		alias := full[strings.LastIndex(full, "\\")+1:]
		if p.eatWord("as") {
			name, err := p.next()
			if err != nil || name.kind != tokIdent {
				return nil, p.err("`as` needs a name")
			}
			alias = name.str
		}
		out = append(out, Statement{Kind: StatementUse, Use: full, As: kind + alias})
		if p.eatOp(",") {
			continue
		}
		return out, p.end()
	}
}

// ---- execution ----

var (
	errBreak    = errors.New("break outside a loop")
	errContinue = errors.New("continue outside a loop")
)

// returned carries the value of a return statement up to the closure.
type returned struct{ value Val }

func (returned) Error() string { return "return outside a closure" }

// interpreter runs PHP statements.
type interpreter struct {
	scope Scope
	env   Env
	echo  func(string)
}

func (in *interpreter) run(statements []Statement) error {
	if in.env.level >= maxLevel {
		return errTooDeep
	}
	in.env.level++
	defer func() { in.env.level-- }()
	for i := range statements {
		if err := in.statement(&statements[i]); err != nil {
			return err
		}
	}
	return nil
}

func (in *interpreter) value(e *Expr) (Val, error) { return e.Eval(in.scope, in.env) }

// loop runs a body once; stop reports a break.
func (in *interpreter) loop(body []Statement) (stop bool, err error) {
	err = in.run(body)
	switch {
	case errors.Is(err, errBreak):
		return true, nil
	case errors.Is(err, errContinue):
		return false, nil
	}
	return err != nil, err
}

func (in *interpreter) statement(s *Statement) error {
	switch s.Kind {
	case StatementUse:
		return nil
	case StatementExpression:
		_, err := in.value(s.Expr)
		return err
	case StatementEcho:
		v, err := in.value(s.Expr)
		if err != nil {
			return err
		}
		text, err := v.ToPHPString()
		if err != nil {
			return err
		}
		in.echo(text)
	case StatementIf:
		cond, err := in.value(s.Expr)
		if err != nil {
			return err
		}
		if cond.IsTruthy() {
			return in.run(s.Body)
		}
		for _, branch := range s.ElseIf {
			if cond, err = in.value(branch.Match); err != nil {
				return err
			}
			if cond.IsTruthy() {
				return in.run(branch.Body)
			}
		}
		return in.run(s.Else)
	case StatementForeach:
		v, err := in.value(s.Expr)
		if err != nil {
			return err
		}
		entries, ok := entriesOf(v)
		if !ok {
			return NewError("foreach() argument must be of type array|object")
		}
		for _, entry := range entries {
			if s.KeyVar != "" {
				in.scope[s.KeyVar] = keyToVal(entry.Key)
			}
			if s.Destructure == nil {
				in.scope[s.ValueVar] = entry.Val
			} else if err := destructure(in.scope, s.Destructure, entry.Val); err != nil {
				return err
			}
			if stop, err := in.loop(s.Body); stop {
				return err
			}
		}
	case StatementFor, StatementWhile:
		for _, e := range s.Init {
			if _, err := in.value(e); err != nil {
				return err
			}
		}
		for n := 0; ; n++ {
			if n >= maxIterations {
				return NewError("a loop ran too long")
			}
			if s.Expr != nil {
				cond, err := in.value(s.Expr)
				if err != nil {
					return err
				}
				if !cond.IsTruthy() {
					break
				}
			}
			if stop, err := in.loop(s.Body); stop {
				return err
			}
			for _, e := range s.Step {
				if _, err := in.value(e); err != nil {
					return err
				}
			}
		}
	case StatementSwitch:
		subject, err := in.value(s.Expr)
		if err != nil {
			return err
		}
		start := -1
		for i, c := range s.Cases {
			if c.Match == nil {
				continue
			}
			v, err := in.value(c.Match)
			if err != nil {
				return err
			}
			if subject.LooseEq(v) {
				start = i
				break
			}
		}
		if start < 0 {
			start = slices.IndexFunc(s.Cases, func(c Case) bool { return c.Match == nil })
		}
		for i := start; i >= 0 && i < len(s.Cases); i++ {
			if err := in.run(s.Cases[i].Body); errors.Is(err, errBreak) {
				return nil
			} else if err != nil {
				return err
			}
		}
	case StatementReturn:
		result := NullVal()
		if s.Expr != nil {
			v, err := in.value(s.Expr)
			if err != nil {
				return err
			}
			result = v
		}
		return returned{result}
	case StatementBreak:
		return errBreak
	case StatementContinue:
		return errContinue
	case StatementUnset:
		return unset(s.Expr, in.scope, in.env)
	}
	return nil
}

// ---- assignment ----

// Settable is implemented by objects whose properties a template may assign, also
// through push(). The object itself changes, so make one per render: never share
// it between requests, or goroutines, unless SetProperty allows for that.
type Settable interface {
	SetProperty(name string, value Val)
}

// SetProperty implements Settable.
func (r *Record) SetProperty(name string, value Val) {
	if r.Properties == nil {
		r.Properties = map[string]Val{}
	}
	r.Properties[name] = value
}

// memberName is the name of a property, which may be computed: $a->$name.
func (e *Expr) memberName(name string, scope Scope, env Env) (string, error) {
	if e.Member == nil {
		return name, nil
	}
	v, err := e.Member.Eval(scope, env)
	if err != nil {
		return "", err
	}
	return v.ToPHPString()
}

// variableName is the name of $name or of a variable variable $$name.
func (e *Expr) variableName(scope Scope, env Env) (string, error) {
	return e.memberName(e.Name, scope, env)
}

func setEntry(entries []Entry, key Key, value Val) []Entry {
	out := slices.Clone(entries)
	for i := range out {
		if out[i].Key.Equal(key) {
			out[i].Val = value
			return out
		}
	}
	return append(out, Entry{Key: key, Val: value})
}

func nextKey(entries []Entry) Key {
	next, found := int64(0), false
	for _, e := range entries {
		if e.Key.IsInt && (!found || e.Key.Int >= next) {
			next, found = e.Key.Int+1, true
		}
	}
	return IntKey(next)
}

// assign replaces the value at target, a variable, array element or property,
// with what update makes of the old one. Arrays are copied, as PHP does.
func assign(target *Expr, scope Scope, env Env, update func(old Val, exists bool) (Val, error)) (Val, error) {
	if env.level++; env.level > maxLevel {
		return NullVal(), errTooDeep
	}
	switch target.Kind {
	case ExprVar:
		name, err := target.variableName(scope, env)
		if err != nil {
			return NullVal(), err
		}
		old, exists := scope[name]
		v, err := checked(update(old, exists))
		if err != nil {
			return NullVal(), err
		}
		scope[name] = v
		return v, nil

	case ExprIndex:
		var key Key
		appending := target.Right == nil
		if !appending {
			index, err := target.Right.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			if key, err = KeyFromVal(index); err != nil {
				return NullVal(), err
			}
		}
		var result Val
		_, err := assign(target.Left, scope, env, func(base Val, _ bool) (Val, error) {
			switch base.Kind {
			case KindObject:
				if s, ok := base.Obj.(Settable); ok && !appending {
					old, found := base.Obj.Property(key.String())
					v, err := checked(update(old, found))
					result = v
					s.SetProperty(key.String(), v)
					return base, err
				}
				return NullVal(), NewError("Cannot assign into this object")
			case KindArray, KindNull:
			default:
				return NullVal(), NewError("Cannot use a scalar value as an array")
			}
			if appending {
				key = nextKey(base.Array)
			}
			old, found := base.Get(key)
			v, err := checked(update(old, found))
			if err != nil {
				return NullVal(), err
			}
			result = v
			return ArrayVal(setEntry(base.Array, key, v)), nil
		})
		return result, err

	case ExprProperty:
		name, err := target.memberName(target.Name, scope, env)
		if err != nil {
			return NullVal(), err
		}
		var result Val
		_, err = assign(target.Left, scope, env, func(base Val, _ bool) (Val, error) {
			old, found, _ := property(base, name)
			v, err := checked(update(old, found))
			if err != nil {
				return NullVal(), err
			}
			result = v
			switch base.Kind {
			case KindObject:
				if s, ok := base.Obj.(Settable); ok {
					s.SetProperty(name, v)
					return base, nil
				}
			case KindArray: // data read like an object
				return ArrayVal(setEntry(base.Array, KeyFromName(name), v)), nil
			}
			return NullVal(), NewError(fmt.Sprintf("Attempt to assign property %q on %s", name, typeName(base)))
		})
		return result, err
	}
	return NullVal(), NewError("Only variables, array elements and properties can be assigned to")
}

func unset(target *Expr, scope Scope, env Env) error {
	if target.Kind == ExprVar {
		name, err := target.variableName(scope, env)
		delete(scope, name)
		return err
	}
	if target.Right == nil {
		return NewError("Cannot unset []")
	}
	index, err := target.Right.Eval(scope, env)
	if err != nil {
		return err
	}
	key, err := KeyFromVal(index)
	if err != nil {
		return err
	}
	if _, ok, err := target.Left.evalQuiet(scope, env); err != nil || !ok {
		return err
	}
	_, err = assign(target.Left, scope, env, func(base Val, _ bool) (Val, error) {
		if base.Kind != KindArray {
			return base, nil
		}
		return ArrayVal(slices.DeleteFunc(slices.Clone(base.Array), func(e Entry) bool { return e.Key.Equal(key) })), nil
	})
	return err
}

// ---- callables ----

// Invocable is implemented by values that can be called: $callback(...).
type Invocable interface {
	Invoke(args []Val) (Val, error)
}

type funcValue struct{ fn Func }

func (funcValue) Property(string) (Val, bool)      { return NullVal(), false }
func (f funcValue) Invoke(args []Val) (Val, error) { return f.fn(args) }

// FuncVal returns a value that a template can call: $name(...).
func FuncVal(fn Func) Val { return ObjectVal(funcValue{fn}) }

// closure is a PHP function or fn expression.
type closure struct {
	expr     *Expr
	captured Scope
	env      Env
}

func (*closure) Property(string) (Val, bool) { return NullVal(), false }

// holds reports whether the variable still has the array that the closure
// captured. In PHP a collection there is the one outside the closure.
func (c *closure) holds(name string, v Val) bool {
	if slices.ContainsFunc(c.expr.Params, func(p Param) bool { return p.Name == name }) {
		return false
	}
	old, ok := c.captured[name]
	return ok && old.Kind == KindArray && v.Kind == KindArray && len(old.Array) == len(v.Array) &&
		(len(v.Array) == 0 || &old.Array[0] == &v.Array[0])
}

func (c *closure) Invoke(args []Val) (Val, error) {
	env := c.env
	if *env.calls >= maxDepth {
		return NullVal(), NewError("closures are nested too deeply")
	}
	*env.calls++
	env.closure = c
	env.level = *env.current // of the caller, not of where the closure was made
	defer func() {
		*env.calls--
		*env.current = env.level
	}()
	scope := maps.Clone(c.captured)
	if scope == nil {
		scope = Scope{}
	}
	for i, param := range c.expr.Params {
		switch {
		case param.Variadic:
			rest := []Val{}
			if i < len(args) {
				rest = args[i:]
			}
			scope[param.Name] = list(rest)
		case i < len(args):
			scope[param.Name] = args[i]
		case param.Default != nil:
			v, err := param.Default.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			scope[param.Name] = v
		default:
			return NullVal(), NewError("Too few arguments to a closure")
		}
	}
	if c.expr.Left != nil { // fn (...) => expression
		return c.expr.Left.Eval(scope, env)
	}
	var echoed strings.Builder
	in := &interpreter{scope: scope, env: env, echo: func(s string) { echoed.WriteString(s) }}
	err := in.run(c.expr.Statements)
	if echoed.Len() > 0 {
		return NullVal(), NewError("echo inside a closure is not supported")
	}
	var result returned
	if errors.As(err, &result) {
		return result.value, nil
	}
	return NullVal(), err
}

// Param is a parameter of a closure.
type Param struct {
	Name     string
	Default  *Expr
	Variadic bool
}

// invoke calls a callable value: a closure, a FuncVal or the name of a function.
func invoke(v Val, args []Val, env Env) (Val, error) {
	switch v.Kind {
	case KindObject:
		if f, ok := v.Obj.(Invocable); ok {
			return f.Invoke(args)
		}
	case KindStr:
		return callFunction(v.Str, args, env)
	}
	return NullVal(), NewError("Value not callable")
}

// params parses the parameter list of a closure, after "(".
func (p *parser) params() ([]Param, error) {
	var out []Param
	for {
		if p.eatOp(")") {
			return out, nil
		}
		var param Param
		// Skip type hints.
		for p.pos < len(p.tokens) && p.tokens[p.pos].kind != tokVar {
			if p.peekWord("&") && p.pos+1 < len(p.tokens) && p.tokens[p.pos+1].kind == tokVar {
				return nil, p.err("by-reference parameters are not supported")
			}
			if p.eatOp("...") {
				param.Variadic = true
				continue
			}
			if p.peekWord("(", ")", ",") {
				return nil, p.err("unsupported parameter")
			}
			p.pos++
		}
		tok, err := p.next()
		if err != nil {
			return nil, err
		}
		param.Name = tok.str
		if p.eatOp("=") {
			if param.Default, err = p.expression(0); err != nil {
				return nil, err
			}
		}
		out = append(out, param)
		if !p.eatOp(",") {
			return out, p.expectOp(")")
		}
	}
}

// closureExpression parses what follows `fn` or `function`.
func (p *parser) closureExpression(arrow bool) (*Expr, error) {
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	params, err := p.params()
	if err != nil {
		return nil, err
	}
	e := &Expr{Kind: ExprClosure, Params: params}
	if !arrow && p.eatWord("use") {
		captured, err := p.enclosed()
		if err != nil {
			return nil, err
		}
		e.Captures = []string{}
		for _, tok := range captured {
			if tok.kind == tokOp && tok.str == "&" {
				return nil, p.err("by-reference variables are not supported")
			}
			if tok.kind == tokVar {
				e.Captures = append(e.Captures, tok.str)
			}
		}
	}
	// Skip the return type.
	if p.eatOp(":") {
		for p.pos < len(p.tokens) && !p.peekWord("=>", "{") {
			p.pos++
		}
	}
	if arrow {
		if err := p.expectOp("=>"); err != nil {
			return nil, err
		}
		e.Left, err = p.expression(powAssign)
		return e, err
	}
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	if e.Statements, err = p.statementsUntil(); err != nil {
		return nil, err
	}
	return e, p.expectOp("}")
}
