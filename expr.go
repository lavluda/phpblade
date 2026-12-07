package blade

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Scope maps Blade/PHP variable names (without $) to their Val.
type Scope map[string]Val

// Translator serves PHP's _i() and __() in templates.
type Translator interface {
	// Translate returns the translation of message, or message itself.
	Translate(message string) string
	// TranslateArgs translates message and then formats it with args.
	TranslateArgs(message string, args ...any) (string, error)
}

// Env holds the runtime environment needed while evaluating Blade expressions.
type Env struct {
	Translate Translator // nil leaves messages untranslated
	Now       Date
}

// ExprKind identifies an expression AST node.
type ExprKind uint8

const (
	ExprLit ExprKind = iota
	ExprVar
	ExprIndex
	ExprArray
	ExprConcat
	ExprCoalesce
	ExprTernary
	ExprAnd
	ExprOr
	ExprNot
	ExprEqual
	ExprCast
	ExprIsset
	ExprEmpty
	ExprCall
	ExprStaticCall
	ExprMethod
)

// CastKind identifies a PHP type cast.
type CastKind uint8

const (
	CastInt CastKind = iota
	CastString
	CastBool
)

// ArrayItem is one element in a PHP array literal `[k => v]` or `[v]`.
type ArrayItem struct {
	Key   *Expr // nil when positional
	Value *Expr
}

// Expr is a parsed PHP expression AST node.
type Expr struct {
	Kind       ExprKind
	Lit        Val
	Name       string
	Class      string
	Method     string
	Left       *Expr
	Right      *Expr
	Cond       *Expr
	WhenTrue   *Expr // nil for elvis `?:`
	WhenFalse  *Expr
	Strict     bool
	Negate     bool
	Cast       CastKind
	Args       []*Expr
	ArrayItems []ArrayItem
}

// ---- lexer ----

type tokenKind uint8

const (
	tokVar tokenKind = iota
	tokIdent
	tokStr
	tokInt
	tokFloat
	tokOp
)

type token struct {
	kind tokenKind
	str  string
	intV int64
	fltV float64
}

var operators = []string{
	"===", "!==", "??", "&&", "||", "==", "!=", "=>", "->", "::", "(", ")", "[", "]", ",", "?", ":", "!", ".", "-",
}

func lex(source string) ([]token, error) {
	chars := []rune(source)
	var tokens []token
	i := 0

	for i < len(chars) {
		ch := chars[i]
		if unicode.IsSpace(ch) {
			i++
			continue
		}
		if ch == '$' {
			name, next := takeWhile(chars, i+1, func(r rune) bool {
				return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
			})
			if name == "" {
				return nil, NewError(fmt.Sprintf("Unsupported PHP in `%s`: a `$` without a name", source))
			}
			tokens = append(tokens, token{kind: tokVar, str: name})
			i = next
			continue
		}
		if ch == '\'' || ch == '"' {
			text, next, err := lexString(chars, i, source)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokStr, str: text})
			i = next
			continue
		}
		if ch >= '0' && ch <= '9' {
			numStr, next := takeWhile(chars, i, func(r rune) bool {
				return (r >= '0' && r <= '9') || r == '.'
			})
			if strings.ContainsRune(numStr, '.') {
				f, err := strconv.ParseFloat(numStr, 64)
				if err != nil {
					return nil, NewError(fmt.Sprintf("Bad number in `%s`", source))
				}
				tokens = append(tokens, token{kind: tokFloat, fltV: f})
			} else {
				n, err := strconv.ParseInt(numStr, 10, 64)
				if err != nil {
					return nil, NewError(fmt.Sprintf("Bad number in `%s`", source))
				}
				tokens = append(tokens, token{kind: tokInt, intV: n})
			}
			i = next
			continue
		}
		if unicode.IsLetter(ch) || ch == '_' || ch == '\\' {
			name, next := takeWhile(chars, i, func(r rune) bool {
				return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '\\'
			})
			tokens = append(tokens, token{kind: tokIdent, str: name})
			i = next
			continue
		}

		end := i + 3
		if end > len(chars) {
			end = len(chars)
		}
		rest := string(chars[i:end])
		matched := ""
		for _, op := range operators {
			if strings.HasPrefix(rest, op) {
				matched = op
				break
			}
		}
		if matched == "" {
			return nil, NewError(fmt.Sprintf("Unsupported PHP in `%s`: unexpected `%c`", source, ch))
		}
		tokens = append(tokens, token{kind: tokOp, str: matched})
		i += len(matched)
	}
	return tokens, nil
}

func takeWhile(chars []rune, start int, accept func(rune) bool) (string, int) {
	end := start
	for end < len(chars) && accept(chars[end]) {
		end++
	}
	return string(chars[start:end]), end
}

func lexString(chars []rune, start int, source string) (string, int, error) {
	quote := chars[start]
	var b strings.Builder
	i := start + 1

	for i < len(chars) {
		ch := chars[i]
		if ch == quote {
			return b.String(), i + 1, nil
		}
		if ch == '\\' && i+1 < len(chars) {
			next := chars[i+1]
			if quote == '\'' {
				if next == '\'' || next == '\\' {
					b.WriteRune(next)
					i += 2
					continue
				}
			} else {
				switch next {
				case 'n':
					b.WriteByte('\n')
					i += 2
					continue
				case 't':
					b.WriteByte('\t')
					i += 2
					continue
				case 'r':
					b.WriteByte('\r')
					i += 2
					continue
				case '"', '\\', '$':
					b.WriteRune(next)
					i += 2
					continue
				}
			}
		}
		if quote == '"' && ch == '$' && i+1 < len(chars) {
			next := chars[i+1]
			if unicode.IsLetter(next) || next == '_' || next == '{' {
				return "", 0, NewError(fmt.Sprintf("Unsupported PHP in `%s`: variable interpolation in a double-quoted string", source))
			}
		}
		b.WriteRune(ch)
		i++
	}
	return "", 0, NewError(fmt.Sprintf("Unterminated string in `%s`", source))
}

// ---- parser ----

// Parse parses a PHP expression string into an Expr AST.
func Parse(source string) (*Expr, error) {
	tokens, err := lex(source)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens, source: source}
	expr, err := p.expression(0)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, p.err("unexpected trailing tokens")
	}
	return expr, nil
}

// ParseForeach parses `$items as $item` or `$items as $key => $item`.
func ParseForeach(source string) (iterable *Expr, keyVar string, hasKey bool, valVar string, err error) {
	tokens, err := lex(source)
	if err != nil {
		return nil, "", false, "", err
	}
	split := -1
	for i, tok := range tokens {
		if tok.kind == tokIdent && tok.str == "as" {
			split = i
			break
		}
	}
	if split < 0 {
		return nil, "", false, "", NewError(fmt.Sprintf("Unsupported @foreach `%s`", source))
	}
	p := &parser{tokens: tokens[:split], source: source}
	iterable, err = p.expression(0)
	if err != nil {
		return nil, "", false, "", err
	}
	if p.pos < len(p.tokens) {
		return nil, "", false, "", p.err("unexpected tokens before `as`")
	}

	rest := tokens[split+1:]
	if len(rest) == 1 && rest[0].kind == tokVar {
		return iterable, "", false, rest[0].str, nil
	}
	if len(rest) == 3 && rest[0].kind == tokVar && rest[1].kind == tokOp && rest[1].str == "=>" && rest[2].kind == tokVar {
		return iterable, rest[0].str, true, rest[2].str, nil
	}
	return nil, "", false, "", NewError(fmt.Sprintf("Unsupported @foreach `%s`", source))
}

// ParseInclude parses `@include('view')` or `@include('view', [...])`.
func ParseInclude(source string) (string, *Expr, error) {
	tokens, err := lex(source)
	if err != nil {
		return "", nil, err
	}
	p := &parser{tokens: tokens, source: source}
	first, err := p.next()
	if err != nil || first.kind != tokStr {
		return "", nil, NewError(fmt.Sprintf("Unsupported @include `%s`", source))
	}
	var data *Expr
	if p.eatOp(",") {
		data, err = p.expression(0)
		if err != nil {
			return "", nil, err
		}
	}
	if p.pos < len(p.tokens) {
		return "", nil, p.err("unexpected trailing tokens")
	}
	return first.str, data, nil
}

// ParseName parses the single string argument of @extends, @section, and @yield.
func ParseName(source string) (string, error) {
	tokens, err := lex(source)
	if err != nil {
		return "", err
	}
	if len(tokens) == 1 && tokens[0].kind == tokStr {
		return tokens[0].str, nil
	}
	return "", NewError(fmt.Sprintf("Unsupported directive argument `%s`", source))
}

type parser struct {
	tokens []token
	pos    int
	source string
}

func (p *parser) err(msg string) error {
	return NewError(fmt.Sprintf("Unsupported PHP in `%s`: %s", p.source, msg))
}

func (p *parser) peek() (token, bool) {
	if p.pos >= len(p.tokens) {
		return token{}, false
	}
	return p.tokens[p.pos], true
}

func (p *parser) next() (token, error) {
	if p.pos >= len(p.tokens) {
		return token{}, p.err("the expression ends too early")
	}
	tok := p.tokens[p.pos]
	p.pos++
	return tok, nil
}

func (p *parser) eatOp(op string) bool {
	if tok, ok := p.peek(); ok && tok.kind == tokOp && tok.str == op {
		p.pos++
		return true
	}
	return false
}

func (p *parser) expectOp(op string) error {
	if p.eatOp(op) {
		return nil
	}
	return p.err(fmt.Sprintf("expected `%s`", op))
}

func (p *parser) expression(minPower uint8) (*Expr, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}

	for {
		tok, ok := p.peek()
		if !ok || tok.kind != tokOp {
			break
		}
		var power uint8
		rightAssoc := false
		switch tok.str {
		case "?":
			power = 1
		case "??":
			power = 2
			rightAssoc = true
		case "||":
			power = 3
		case "&&":
			power = 4
		case "==", "!=", "===", "!==":
			power = 5
		case ".":
			power = 6
		default:
			return left, nil
		}
		if power < minPower {
			break
		}
		p.pos++

		if tok.str == "?" {
			var whenTrue *Expr
			if !p.eatOp(":") {
				branch, err := p.expression(2)
				if err != nil {
					return nil, err
				}
				if err := p.expectOp(":"); err != nil {
					return nil, err
				}
				whenTrue = branch
			}
			whenFalse, err := p.expression(2)
			if err != nil {
				return nil, err
			}
			left = &Expr{Kind: ExprTernary, Cond: left, WhenTrue: whenTrue, WhenFalse: whenFalse}
			continue
		}

		nextMin := power + 1
		if rightAssoc {
			nextMin = power
		}
		right, err := p.expression(nextMin)
		if err != nil {
			return nil, err
		}
		switch tok.str {
		case "??":
			left = &Expr{Kind: ExprCoalesce, Left: left, Right: right}
		case "||":
			left = &Expr{Kind: ExprOr, Left: left, Right: right}
		case "&&":
			left = &Expr{Kind: ExprAnd, Left: left, Right: right}
		case ".":
			left = &Expr{Kind: ExprConcat, Left: left, Right: right}
		case "==":
			left = &Expr{Kind: ExprEqual, Left: left, Right: right, Strict: false, Negate: false}
		case "!=":
			left = &Expr{Kind: ExprEqual, Left: left, Right: right, Strict: false, Negate: true}
		case "===":
			left = &Expr{Kind: ExprEqual, Left: left, Right: right, Strict: true, Negate: false}
		case "!==":
			left = &Expr{Kind: ExprEqual, Left: left, Right: right, Strict: true, Negate: true}
		}
	}

	return left, nil
}

func (p *parser) unary() (*Expr, error) {
	if p.eatOp("!") {
		inner, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &Expr{Kind: ExprNot, Left: inner}, nil
	}
	if p.eatOp("-") {
		inner, err := p.unary()
		if err != nil {
			return nil, err
		}
		if inner.Kind == ExprLit && inner.Lit.Kind == KindInt {
			return &Expr{Kind: ExprLit, Lit: IntVal(-inner.Lit.Int)}, nil
		}
		if inner.Kind == ExprLit && inner.Lit.Kind == KindFloat {
			return &Expr{Kind: ExprLit, Lit: FloatVal(-inner.Lit.Float)}, nil
		}
		return nil, p.err("a minus sign before something other than a number")
	}
	if p.pos+2 < len(p.tokens) &&
		p.tokens[p.pos].kind == tokOp && p.tokens[p.pos].str == "(" &&
		p.tokens[p.pos+1].kind == tokIdent &&
		p.tokens[p.pos+2].kind == tokOp && p.tokens[p.pos+2].str == ")" {
		var cast CastKind
		matched := true
		switch p.tokens[p.pos+1].str {
		case "int", "integer":
			cast = CastInt
		case "string":
			cast = CastString
		case "bool", "boolean":
			cast = CastBool
		default:
			matched = false
		}
		if matched {
			p.pos += 3
			inner, err := p.unary()
			if err != nil {
				return nil, err
			}
			return &Expr{Kind: ExprCast, Cast: cast, Left: inner}, nil
		}
	}
	return p.postfix()
}

func (p *parser) postfix() (*Expr, error) {
	expr, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		if p.eatOp("[") {
			idx, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			if err := p.expectOp("]"); err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprIndex, Left: expr, Right: idx}
		} else if p.eatOp("->") {
			tok, err := p.next()
			if err != nil || tok.kind != tokIdent {
				return nil, p.err("a method name is missing")
			}
			if err := p.expectOp("("); err != nil {
				return nil, err
			}
			args, err := p.arguments()
			if err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprMethod, Left: expr, Method: tok.str, Args: args}
		} else {
			return expr, nil
		}
	}
}

func (p *parser) arguments() ([]*Expr, error) {
	var args []*Expr
	if p.eatOp(")") {
		return args, nil
	}
	for {
		arg, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if p.eatOp(")") {
			return args, nil
		}
		if err := p.expectOp(","); err != nil {
			return nil, err
		}
	}
}

func (p *parser) primary() (*Expr, error) {
	tok, err := p.next()
	if err != nil {
		return nil, err
	}
	switch tok.kind {
	case tokVar:
		return &Expr{Kind: ExprVar, Name: tok.str}, nil
	case tokStr:
		return &Expr{Kind: ExprLit, Lit: StrVal(tok.str)}, nil
	case tokInt:
		return &Expr{Kind: ExprLit, Lit: IntVal(tok.intV)}, nil
	case tokFloat:
		return &Expr{Kind: ExprLit, Lit: FloatVal(tok.fltV)}, nil
	case tokOp:
		if tok.str == "(" {
			inner, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			if err := p.expectOp(")"); err != nil {
				return nil, err
			}
			return inner, nil
		}
		if tok.str == "[" {
			return p.array()
		}
		return nil, p.err(fmt.Sprintf("unexpected `%s`", tok.str))
	case tokIdent:
		return p.name(tok.str)
	default:
		return nil, p.err("unexpected token")
	}
}

func (p *parser) array() (*Expr, error) {
	var items []ArrayItem
	if p.eatOp("]") {
		return &Expr{Kind: ExprArray, ArrayItems: items}, nil
	}
	for {
		first, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		if p.eatOp("=>") {
			val, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			items = append(items, ArrayItem{Key: first, Value: val})
		} else {
			items = append(items, ArrayItem{Value: first})
		}
		if p.eatOp("]") {
			return &Expr{Kind: ExprArray, ArrayItems: items}, nil
		}
		if err := p.expectOp(","); err != nil {
			return nil, err
		}
		if p.eatOp("]") {
			return &Expr{Kind: ExprArray, ArrayItems: items}, nil
		}
	}
}

func (p *parser) name(name string) (*Expr, error) {
	switch strings.ToLower(name) {
	case "true":
		return &Expr{Kind: ExprLit, Lit: BoolVal(true)}, nil
	case "false":
		return &Expr{Kind: ExprLit, Lit: BoolVal(false)}, nil
	case "null":
		return &Expr{Kind: ExprLit, Lit: NullVal()}, nil
	}

	if p.eatOp("::") {
		tok, err := p.next()
		if err != nil || tok.kind != tokIdent {
			return nil, p.err("a static method name is missing")
		}
		if err := p.expectOp("("); err != nil {
			return nil, err
		}
		args, err := p.arguments()
		if err != nil {
			return nil, err
		}
		return &Expr{
			Kind:   ExprStaticCall,
			Class:  strings.TrimLeft(name, "\\"),
			Method: tok.str,
			Args:   args,
		}, nil
	}

	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	args, err := p.arguments()
	if err != nil {
		return nil, err
	}

	switch strings.ToLower(name) {
	case "isset":
		return &Expr{Kind: ExprIsset, Args: args}, nil
	case "empty":
		if len(args) == 1 {
			return &Expr{Kind: ExprEmpty, Left: args[0]}, nil
		}
	}
	return &Expr{Kind: ExprCall, Name: strings.TrimLeft(name, "\\"), Args: args}, nil
}

// ---- evaluation ----

// Eval evaluates the expression in scope and env.
func (e *Expr) Eval(scope Scope, env Env) (Val, error) {
	switch e.Kind {
	case ExprLit:
		return e.Lit, nil

	case ExprVar:
		val, ok := scope[e.Name]
		if !ok {
			return NullVal(), NewError(fmt.Sprintf("Undefined variable $%s", e.Name))
		}
		return val, nil

	case ExprIndex:
		baseVal, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		idxVal, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		key, err := KeyFromVal(idxVal)
		if err != nil {
			return NullVal(), err
		}
		if baseVal.Kind == KindArray {
			v, ok := baseVal.Get(key)
			if !ok {
				return NullVal(), NewError(fmt.Sprintf("Undefined array key %s", quoteKey(key)))
			}
			return v, nil
		}
		return NullVal(), nil

	case ExprArray:
		entries := make([]Entry, 0, len(e.ArrayItems))
		var nextIndex int64
		for _, item := range e.ArrayItems {
			val, err := item.Value.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			var key Key
			if item.Key != nil {
				kv, err := item.Key.Eval(scope, env)
				if err != nil {
					return NullVal(), err
				}
				key, err = KeyFromVal(kv)
				if err != nil {
					return NullVal(), err
				}
			} else {
				key = IntKey(nextIndex)
			}
			if key.IsInt && key.Int+1 > nextIndex {
				nextIndex = key.Int + 1
			}
			entries = append(entries, Entry{Key: key, Val: val})
		}
		return ArrayVal(entries), nil

	case ExprConcat:
		lv, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		ls, err := lv.ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		rv, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		rs, err := rv.ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		return StrVal(ls + rs), nil

	case ExprCoalesce:
		lv, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if ok && !lv.IsNull() {
			return lv, nil
		}
		return e.Right.Eval(scope, env)

	case ExprTernary:
		cv, err := e.Cond.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if cv.IsTruthy() {
			if e.WhenTrue != nil {
				return e.WhenTrue.Eval(scope, env)
			}
			return cv, nil
		}
		return e.WhenFalse.Eval(scope, env)

	case ExprAnd:
		lv, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if !lv.IsTruthy() {
			return BoolVal(false), nil
		}
		rv, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return BoolVal(rv.IsTruthy()), nil

	case ExprOr:
		lv, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if lv.IsTruthy() {
			return BoolVal(true), nil
		}
		rv, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return BoolVal(rv.IsTruthy()), nil

	case ExprNot:
		v, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return BoolVal(!v.IsTruthy()), nil

	case ExprEqual:
		lv, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		rv, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		var eq bool
		if e.Strict {
			eq = lv.StrictEq(rv)
		} else {
			eq = lv.LooseEq(rv)
		}
		return BoolVal(eq != e.Negate), nil

	case ExprCast:
		v, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return castValue(e.Cast, v)

	case ExprIsset:
		for _, arg := range e.Args {
			v, ok, err := arg.evalQuiet(scope, env)
			if err != nil {
				return NullVal(), err
			}
			if !ok || v.IsNull() {
				return BoolVal(false), nil
			}
		}
		return BoolVal(true), nil

	case ExprEmpty:
		v, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return BoolVal(!ok || !v.IsTruthy()), nil

	case ExprCall:
		return callFunction(e.Name, e.Args, scope, env)

	case ExprStaticCall:
		return callStatic(e.Class, e.Method, e.Args, scope, env)

	case ExprMethod:
		return callMethod(e.Left, e.Method, e.Args, scope, env)
	}

	return NullVal(), NewError("Unknown expression kind")
}

func (e *Expr) evalQuiet(scope Scope, env Env) (Val, bool, error) {
	switch e.Kind {
	case ExprVar:
		val, ok := scope[e.Name]
		return val, ok, nil
	case ExprIndex:
		baseVal, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil || !ok {
			return NullVal(), false, err
		}
		idxVal, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), false, err
		}
		key, err := KeyFromVal(idxVal)
		if err != nil {
			return NullVal(), false, err
		}
		switch baseVal.Kind {
		case KindArray:
			v, found := baseVal.Get(key)
			return v, found, nil
		case KindStr:
			if key.IsInt && key.Int >= 0 {
				runes := []rune(baseVal.Str)
				if int(key.Int) < len(runes) {
					return StrVal(string(runes[key.Int])), true, nil
				}
			}
			return NullVal(), false, nil
		default:
			return NullVal(), false, nil
		}
	default:
		v, err := e.Eval(scope, env)
		if err != nil {
			return NullVal(), false, err
		}
		return v, true, nil
	}
}

func quoteKey(k Key) string {
	if k.IsInt {
		return strconv.FormatInt(k.Int, 10)
	}
	return fmt.Sprintf("%q", k.Str)
}

func castValue(cast CastKind, v Val) (Val, error) {
	switch cast {
	case CastBool:
		return BoolVal(v.IsTruthy()), nil
	case CastString:
		s, err := v.ToPHPString()
		if err != nil {
			return NullVal(), err
		}
		return StrVal(s), nil
	case CastInt:
		return IntVal(ToPHPInt(v)), nil
	default:
		return NullVal(), nil
	}
}

// ToPHPInt mirrors PHP (int) $value.
func ToPHPInt(v Val) int64 {
	switch v.Kind {
	case KindNull:
		return 0
	case KindBool:
		if v.Bool {
			return 1
		}
		return 0
	case KindInt:
		return v.Int
	case KindFloat:
		return int64(v.Float)
	case KindStr:
		return leadingInt(v.Str)
	case KindArray:
		if len(v.Array) > 0 {
			return 1
		}
		return 0
	case KindDate:
		return v.Date.Time.Unix()
	default:
		return 0
	}
}

func leadingInt(text string) int64 {
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	end := 0
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if (ch >= '0' && ch <= '9') || (i == 0 && (ch == '-' || ch == '+')) {
			end = i + 1
		} else {
			break
		}
	}
	n, err := strconv.ParseInt(trimmed[:end], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func translate(env Env, message Val) (Val, error) {
	msg, err := message.ToPHPString()
	if err != nil {
		return NullVal(), err
	}
	if env.Translate == nil {
		return StrVal(msg), nil
	}
	return StrVal(env.Translate.Translate(msg)), nil
}

func translateArgs(env Env, message Val, args []Val) (Val, error) {
	msg, err := message.ToPHPString()
	if err != nil {
		return NullVal(), err
	}
	formatArgs := make([]any, len(args))
	for i, arg := range args {
		if formatArgs[i], err = formatArg(arg); err != nil {
			return NullVal(), err
		}
	}
	if env.Translate == nil {
		return StrVal(fmt.Sprintf(msg, formatArgs...)), nil
	}
	res, err := env.Translate.TranslateArgs(msg, formatArgs...)
	if err != nil {
		return NullVal(), NewError(err.Error())
	}
	return StrVal(res), nil
}

func arrayValues(array Val) []Val {
	values := make([]Val, len(array.Array))
	for i, entry := range array.Array {
		values[i] = entry.Val
	}
	return values
}

func callFunction(name string, args []*Expr, scope Scope, env Env) (Val, error) {
	vals := make([]Val, len(args))
	for i, arg := range args {
		v, err := arg.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		vals[i] = v
	}

	switch name {
	case "_i":
		// As in PHP's gettext helper: a null second argument means no
		// formatting, an array holds the format arguments, and otherwise
		// every argument after the message is one.
		switch {
		case len(vals) == 0:
		case len(vals) == 1 || vals[1].Kind == KindNull:
			return translate(env, vals[0])
		case vals[1].Kind == KindArray:
			return translateArgs(env, vals[0], arrayValues(vals[1]))
		default:
			return translateArgs(env, vals[0], vals[1:])
		}

	case "__":
		if len(vals) == 1 {
			return translate(env, vals[0])
		}
		if len(vals) == 2 && vals[1].Kind == KindArray {
			return translateArgs(env, vals[0], arrayValues(vals[1]))
		}

	case "date":
		if len(vals) == 1 {
			format, err := vals[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			out, err := env.Now.Format(format)
			if err != nil {
				return NullVal(), err
			}
			return StrVal(out), nil
		}

	case "preg_replace":
		if len(vals) == 3 {
			patStr, err := vals[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			repStr, err := vals[1].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			subjStr, err := vals[2].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			re, err := phpRegex(patStr)
			if err != nil {
				return NullVal(), err
			}
			rep := phpReplacement(repStr)
			return StrVal(re.ReplaceAllString(subjStr, rep)), nil
		}
	}

	return NullVal(), NewError(fmt.Sprintf("Call to undefined function %s() with %d argument(s)", name, len(vals)))
}

func formatArg(v Val) (any, error) {
	switch v.Kind {
	case KindNull:
		return nil, nil
	case KindBool:
		return v.Bool, nil
	case KindInt:
		return v.Int, nil
	case KindFloat:
		return v.Float, nil
	case KindStr:
		return v.Str, nil
	default:
		return v.ToPHPString()
	}
}

func phpRegex(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, NewError("preg_replace(): empty regular expression")
	}
	runes := []rune(pattern)
	delim := runes[0]
	end := -1
	for i := len(runes) - 1; i > 0; i-- {
		if runes[i] == delim {
			end = i
			break
		}
	}
	if end <= 0 {
		return nil, NewError("preg_replace(): no ending delimiter")
	}
	delimStr := string(delim)
	body := strings.ReplaceAll(string(runes[1:end]), "\\"+delimStr, delimStr)
	var flags strings.Builder
	for _, f := range runes[end+1:] {
		switch f {
		case 'i', 'm', 's':
			flags.WriteRune(f)
		}
	}
	src := body
	if flags.Len() > 0 {
		src = fmt.Sprintf("(?%s)%s", flags.String(), body)
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, NewError(fmt.Sprintf("preg_replace(): %v", err))
	}
	return re, nil
}

func phpReplacement(rep string) string {
	var out strings.Builder
	runes := []rune(rep)
	for i := 0; i < len(runes); {
		ch := runes[i]
		if (ch == '$' || ch == '\\') && i+1 < len(runes) && runes[i+1] >= '0' && runes[i+1] <= '9' {
			fmt.Fprintf(&out, "${%c}", runes[i+1])
			i += 2
		} else if ch == '$' {
			out.WriteString("$$")
			i++
		} else {
			out.WriteRune(ch)
			i++
		}
	}
	return out.String()
}

func callStatic(class, method string, args []*Expr, scope Scope, env Env) (Val, error) {
	if class != "Carbon\\Carbon" && class != "Carbon" {
		return NullVal(), NewError(fmt.Sprintf("Class \"%s\" not found", class))
	}
	vals := make([]Val, len(args))
	for i, arg := range args {
		v, err := arg.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		vals[i] = v
	}

	switch method {
	case "now":
		if len(vals) == 0 {
			return DateVal(env.Now), nil
		}
	case "parse":
		if len(vals) == 1 {
			text, err := vals[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			d, err := ParseDate(text)
			if err != nil {
				return NullVal(), err
			}
			return DateVal(d), nil
		}
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method %s::%s()", class, method))
}

func callMethod(target *Expr, method string, args []*Expr, scope Scope, env Env) (Val, error) {
	tv, err := target.Eval(scope, env)
	if err != nil {
		return NullVal(), err
	}
	if tv.Kind != KindDate {
		return NullVal(), NewError(fmt.Sprintf("Call to a member function %s() on a non-object", method))
	}
	vals := make([]Val, len(args))
	for i, arg := range args {
		v, err := arg.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		vals[i] = v
	}

	switch method {
	case "format":
		if len(vals) == 1 {
			format, err := vals[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			out, err := tv.Date.Format(format)
			if err != nil {
				return NullVal(), err
			}
			return StrVal(out), nil
		}
	case "diffInDays":
		if len(vals) == 2 && vals[0].Kind == KindDate && vals[1].IsTruthy() {
			return IntVal(tv.Date.WholeDaysBetween(vals[0].Date)), nil
		}
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method Carbon\\Carbon::%s()", method))
}
