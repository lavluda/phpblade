package blade

import (
	"cmp"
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

	// Functions are called as name(...). They take precedence over built-ins.
	Functions map[string]Func
	// Statics are called as Class::method(...) and keyed that way, with or
	// without the namespace of the class.
	Statics map[string]Func
	// Constants are read as NAME or Class::NAME.
	Constants map[string]Val
	// Directives are custom directives, keyed without "@": the result of
	// @name(...) is printed unescaped.
	Directives map[string]Func
	// Conditions are custom conditionals, like Blade::if: @name(...) ...
	// @else ... @endname.
	Conditions map[string]Func
	// Services are what @inject('variable', 'Name') assigns, keyed by Name.
	Services map[string]Val
	// Shared variables are visible in every view and component, like
	// View::share.
	Shared Scope
	// NoDoubleEncode makes {{ }} leave existing HTML entities as they are,
	// like Blade::withoutDoubleEncoding.
	NoDoubleEncode bool

	state   *renderState
	imports map[string]string // `use` statements of the view being rendered
}

// className resolves a name that the view imported with `use`.
func (env Env) className(name string) string {
	if full, ok := env.imports[name]; ok {
		return full
	}
	return name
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
	ExprProperty
	ExprCompare
	ExprArithmetic
	ExprNegate
	ExprXor
	ExprAssign
	ExprStep
	ExprConstant
	ExprCondition
)

// CastKind identifies a PHP type cast.
type CastKind uint8

const (
	CastInt CastKind = iota
	CastString
	CastBool
	CastFloat
	CastArray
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
	Op         string // operator of a comparison, arithmetic or assignment
	NullSafe   bool   // part of a ?-> chain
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
	tokInterp
)

type token struct {
	kind  tokenKind
	str   string
	intV  int64
	fltV  float64
	parts []interpPart
}

var operators = []string{
	"===", "!==", "<=>", "??=", "?->", "??", "&&", "||", "==", "!=", "<>", "<=", ">=", "=>", "->", "::",
	"++", "--", "+=", "-=", ".=", "*=", "/=",
	"|", "&", "(", ")", "[", "]", ",", "?", ":", "!", ".", "-", "+", "*", "/", "%", "<", ">", "=", ";",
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
		if ch == '#' || (ch == '/' && i+1 < len(chars) && chars[i+1] == '/') {
			for i < len(chars) && chars[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && i+1 < len(chars) && chars[i+1] == '*' {
			end := i + 2
			for end+1 < len(chars) && (chars[end] != '*' || chars[end+1] != '/') {
				end++
			}
			i = min(end+2, len(chars))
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
			text, parts, next, err := lexString(chars, i, source)
			if err != nil {
				return nil, err
			}
			if parts != nil {
				tokens = append(tokens, token{kind: tokInterp, parts: parts})
			} else {
				tokens = append(tokens, token{kind: tokStr, str: text})
			}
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

// interpPart is a piece of a double-quoted string with variables in it: either
// literal text or PHP source.
type interpPart struct {
	text   string
	source string
}

func lexString(chars []rune, start int, source string) (string, []interpPart, int, error) {
	quote := chars[start]
	var b strings.Builder
	var parts []interpPart
	i := start + 1
	isName := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	isNameStart := func(r rune) bool { return unicode.IsLetter(r) || r == '_' }
	embed := func(code string) {
		parts = append(parts, interpPart{text: b.String()}, interpPart{source: code})
		b.Reset()
	}

	for i < len(chars) {
		ch := chars[i]
		if ch == quote {
			if parts != nil {
				parts = append(parts, interpPart{text: b.String()})
			}
			return b.String(), parts, i + 1, nil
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
		if quote == '"' && ch == '$' && i+1 < len(chars) && isNameStart(chars[i+1]) {
			// "$name", "$name[key]" and "$name->property"
			name, end := takeWhile(chars, i+1, isName)
			code := "$" + name
			switch {
			case end < len(chars) && chars[end] == '[':
				key, after := takeWhile(chars, end+1, func(r rune) bool { return r != ']' && r != '"' })
				if after < len(chars) && chars[after] == ']' {
					if key != "" && isNameStart([]rune(key)[0]) {
						key = "'" + key + "'"
					}
					code, end = code+"["+key+"]", after+1
				}
			case end+2 < len(chars) && chars[end] == '-' && chars[end+1] == '>' && isNameStart(chars[end+2]):
				prop, after := takeWhile(chars, end+2, isName)
				code, end = code+"->"+prop, after
			}
			embed(code)
			i = end
			continue
		}
		if quote == '"' && ch == '{' && i+1 < len(chars) && chars[i+1] == '$' {
			depth, end := 0, i
			for ; end < len(chars); end++ {
				if chars[end] == '{' {
					depth++
				} else if chars[end] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if end < len(chars) {
				embed(string(chars[i+1 : end]))
				i = end + 1
				continue
			}
		}
		if quote == '"' && ch == '$' && i+1 < len(chars) && chars[i+1] == '{' {
			return "", nil, 0, NewError(fmt.Sprintf("Unsupported PHP in `%s`: ${} interpolation", source))
		}
		b.WriteRune(ch)
		i++
	}
	return "", nil, 0, NewError(fmt.Sprintf("Unterminated string in `%s`", source))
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
	iterable, keyVar, hasKey, valVar, bindings, err := parseForeach(source)
	if err == nil && bindings != nil {
		err = NewError(fmt.Sprintf("Unsupported @foreach `%s`: it destructures its values", source))
	}
	return iterable, keyVar, hasKey, valVar, err
}

// parseForeach also accepts `[$a, $b]`, `['key' => $a]` and `list($a, $b)` as
// the value, which it returns as bindings.
func parseForeach(source string) (iterable *Expr, keyVar string, hasKey bool, valVar string, bindings []Binding, err error) {
	fail := func(e error) (*Expr, string, bool, string, []Binding, error) {
		if e == nil {
			e = NewError(fmt.Sprintf("Unsupported @foreach `%s`", source))
		}
		return nil, "", false, "", nil, e
	}
	tokens, err := lex(source)
	if err != nil {
		return fail(err)
	}
	split := -1
	for i, tok := range tokens {
		if tok.kind == tokIdent && tok.str == "as" {
			split = i
			break
		}
	}
	if split < 0 {
		return fail(nil)
	}
	p := &parser{tokens: tokens[:split], source: source}
	iterable, err = p.expression(0)
	if err != nil {
		return fail(err)
	}
	if p.pos < len(p.tokens) {
		return fail(p.err("unexpected tokens before `as`"))
	}

	p = &parser{tokens: tokens[split+1:], source: source}
	if len(p.tokens) > 2 && p.tokens[0].kind == tokVar && p.tokens[1].kind == tokOp && p.tokens[1].str == "=>" {
		keyVar, hasKey, p.pos = p.tokens[0].str, true, 2
	}
	value, err := p.next()
	if err != nil {
		return fail(nil)
	}
	switch {
	case value.kind == tokVar:
		valVar = value.str
	case value.kind == tokOp && value.str == "[":
		if bindings, err = p.bindings("]"); err != nil {
			return fail(err)
		}
	case value.kind == tokIdent && strings.EqualFold(value.str, "list") && p.eatOp("("):
		if bindings, err = p.bindings(")"); err != nil {
			return fail(err)
		}
	default:
		return fail(nil)
	}
	if p.pos < len(p.tokens) {
		return fail(nil)
	}
	return iterable, keyVar, hasKey, valVar, bindings, nil
}

// bindings parses the variables of a destructuring pattern up to end.
func (p *parser) bindings(end string) ([]Binding, error) {
	var out []Binding
	keyed, positional := false, false
	for index := int64(0); ; index++ {
		if p.eatOp(end) {
			break
		}
		if p.eatOp(",") { // a skipped position
			continue
		}
		tok, err := p.next()
		if err != nil {
			return nil, err
		}
		key := IntKey(index)
		if (tok.kind == tokStr || tok.kind == tokInt) && p.eatOp("=>") {
			if keyed = true; tok.kind == tokStr {
				key = KeyFromName(tok.str)
			} else {
				key = IntKey(tok.intV)
			}
			if tok, err = p.next(); err != nil {
				return nil, err
			}
		} else {
			positional = true
		}
		if tok.kind != tokVar {
			return nil, p.err("only variables can be destructured into")
		}
		out = append(out, Binding{Key: key, Var: tok.str})
		if p.eatOp(end) {
			break
		}
		if err := p.expectOp(","); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 || (keyed && positional) {
		return nil, p.err("a destructuring pattern is empty or mixes keys and positions")
	}
	return out, nil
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

// Binding powers, lowest first, in PHP's order.
const (
	powOr uint8 = iota + 1
	powXor
	powAnd
	powAssign
	powTernary
	powCoalesce
	powBoolOr
	powBoolAnd
	powBitOr
	powBitAnd
	powEquality
	powComparison
	powConcat
	powAdditive
	powMultiplicative
)

func infixPower(tok token) uint8 {
	if tok.kind == tokIdent {
		switch strings.ToLower(tok.str) {
		case "or":
			return powOr
		case "xor":
			return powXor
		case "and":
			return powAnd
		}
		return 0
	}
	if tok.kind != tokOp {
		return 0
	}
	switch tok.str {
	case "=", "+=", "-=", ".=", "*=", "/=", "??=":
		return powAssign
	case "?":
		return powTernary
	case "??":
		return powCoalesce
	case "||":
		return powBoolOr
	case "&&":
		return powBoolAnd
	case "|":
		return powBitOr
	case "&":
		return powBitAnd
	case "==", "!=", "<>", "===", "!==", "<=>":
		return powEquality
	case "<", "<=", ">", ">=":
		return powComparison
	case ".":
		return powConcat
	case "+", "-":
		return powAdditive
	case "*", "/", "%":
		return powMultiplicative
	}
	return 0
}

func (p *parser) expression(minPower uint8) (*Expr, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}

	for {
		tok, ok := p.peek()
		if !ok {
			break
		}
		power := infixPower(tok)
		if power == 0 {
			break
		}
		// An assignment binds to the variable before it, whatever is further
		// left: `!$x = f()` assigns first.
		if power == powAssign {
			if left.Kind != ExprVar {
				return nil, p.err("only a variable can be assigned to")
			}
			p.pos++
			right, err := p.expression(powAssign)
			if err != nil {
				return nil, err
			}
			left = &Expr{Kind: ExprAssign, Name: left.Name, Op: tok.str, Right: right}
			continue
		}
		if power < minPower {
			break
		}
		p.pos++

		if tok.str == "?" && tok.kind == tokOp {
			var whenTrue *Expr
			if !p.eatOp(":") {
				branch, err := p.expression(powAssign)
				if err != nil {
					return nil, err
				}
				if err := p.expectOp(":"); err != nil {
					return nil, err
				}
				whenTrue = branch
			}
			whenFalse, err := p.expression(powCoalesce)
			if err != nil {
				return nil, err
			}
			left = &Expr{Kind: ExprTernary, Cond: left, WhenTrue: whenTrue, WhenFalse: whenFalse}
			continue
		}

		nextMin := power + 1
		if power == powCoalesce {
			nextMin = power
		}
		right, err := p.expression(nextMin)
		if err != nil {
			return nil, err
		}
		node := &Expr{Left: left, Right: right, Op: tok.str}
		switch op := strings.ToLower(tok.str); op {
		case "??":
			node.Kind = ExprCoalesce
		case "||", "or":
			node.Kind = ExprOr
		case "&&", "and":
			node.Kind = ExprAnd
		case "xor":
			node.Kind = ExprXor
		case ".":
			node.Kind = ExprConcat
		case "==", "!=", "<>", "===", "!==":
			node.Kind = ExprEqual
			node.Strict = len(op) == 3
			node.Negate = op[0] == '!' || op == "<>"
		case "<", "<=", ">", ">=", "<=>":
			node.Kind = ExprCompare
		default:
			node.Kind = ExprArithmetic
		}
		left = node
	}

	return left, nil
}

var casts = map[string]CastKind{
	"int": CastInt, "integer": CastInt, "string": CastString, "bool": CastBool, "boolean": CastBool,
	"float": CastFloat, "double": CastFloat, "array": CastArray,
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
		return &Expr{Kind: ExprNegate, Left: inner}, nil
	}
	for _, op := range []string{"++", "--"} {
		if p.eatOp(op) {
			tok, err := p.next()
			if err != nil || tok.kind != tokVar {
				return nil, p.err("only a variable can be incremented")
			}
			return &Expr{Kind: ExprStep, Name: tok.str, Op: op, Strict: true}, nil
		}
	}
	if p.pos+2 < len(p.tokens) &&
		p.tokens[p.pos].kind == tokOp && p.tokens[p.pos].str == "(" &&
		p.tokens[p.pos+1].kind == tokIdent &&
		p.tokens[p.pos+2].kind == tokOp && p.tokens[p.pos+2].str == ")" {
		if cast, ok := casts[strings.ToLower(p.tokens[p.pos+1].str)]; ok {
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
	nullSafe := false
	for {
		switch {
		case p.eatOp("["):
			idx, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			if err := p.expectOp("]"); err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprIndex, Left: expr, Right: idx, NullSafe: nullSafe}
		case p.eatOp("->") || p.peekNullSafe(&nullSafe):
			tok, err := p.next()
			if err != nil || tok.kind != tokIdent {
				return nil, p.err("a property or method name is missing")
			}
			if !p.eatOp("(") {
				expr = &Expr{Kind: ExprProperty, Left: expr, Name: tok.str, NullSafe: nullSafe}
				continue
			}
			args, err := p.arguments()
			if err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprMethod, Left: expr, Method: tok.str, Args: args, NullSafe: nullSafe}
		case expr.Kind == ExprVar && p.eatOp("++"):
			expr = &Expr{Kind: ExprStep, Name: expr.Name, Op: "++"}
		case expr.Kind == ExprVar && p.eatOp("--"):
			expr = &Expr{Kind: ExprStep, Name: expr.Name, Op: "--"}
		default:
			return expr, nil
		}
	}
}

// peekNullSafe consumes `?->` and remembers that the chain may stop at null.
func (p *parser) peekNullSafe(nullSafe *bool) bool {
	if p.eatOp("?->") {
		*nullSafe = true
		return true
	}
	return false
}

func (p *parser) arguments() ([]*Expr, error) {
	var args []*Expr
	for {
		if p.eatOp(")") {
			return args, nil
		}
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
	case tokInterp:
		expr := &Expr{Kind: ExprLit, Lit: StrVal("")}
		for _, part := range tok.parts {
			piece := &Expr{Kind: ExprLit, Lit: StrVal(part.text)}
			if part.source != "" {
				if piece, err = Parse(part.source); err != nil {
					return nil, err
				}
			}
			expr = &Expr{Kind: ExprConcat, Left: expr, Right: piece}
		}
		return expr, nil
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
			return p.array("]")
		}
		return nil, p.err(fmt.Sprintf("unexpected `%s`", tok.str))
	case tokIdent:
		return p.name(tok.str)
	default:
		return nil, p.err("unexpected token")
	}
}

func (p *parser) array(end string) (*Expr, error) {
	var items []ArrayItem
	if p.eatOp(end) {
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
		if p.eatOp(end) {
			return &Expr{Kind: ExprArray, ArrayItems: items}, nil
		}
		if err := p.expectOp(","); err != nil {
			return nil, err
		}
		if p.eatOp(end) {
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
		class := strings.TrimLeft(name, "\\")
		if !p.eatOp("(") {
			return &Expr{Kind: ExprConstant, Name: class + "::" + tok.str}, nil
		}
		args, err := p.arguments()
		if err != nil {
			return nil, err
		}
		return &Expr{Kind: ExprStaticCall, Class: class, Method: tok.str, Args: args}, nil
	}

	if !p.eatOp("(") {
		return &Expr{Kind: ExprConstant, Name: strings.TrimLeft(name, "\\")}, nil
	}
	if strings.EqualFold(name, "array") {
		return p.array(")")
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
		if baseVal.IsNull() && e.NullSafe {
			return NullVal(), nil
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
		if baseVal.Kind == KindObject {
			v, _ := baseVal.Obj.Property(key.String())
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
		vals, err := evalAll(e.Args, scope, env)
		if err != nil {
			return NullVal(), err
		}
		return callFunction(e.Name, vals, env)

	case ExprStaticCall:
		vals, err := evalAll(e.Args, scope, env)
		if err != nil {
			return NullVal(), err
		}
		return callStatic(e.Class, e.Method, vals, env)

	case ExprMethod:
		return callMethod(e, scope, env)

	case ExprProperty:
		base, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if base.IsNull() && e.NullSafe {
			return NullVal(), nil
		}
		v, _, ok := property(base, e.Name)
		if !ok {
			return NullVal(), NewError(fmt.Sprintf("Attempt to read property %q on %s", e.Name, typeName(base)))
		}
		return v, nil

	case ExprCompare, ExprArithmetic, ExprXor:
		lv, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		rv, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		switch e.Kind {
		case ExprXor:
			return BoolVal(lv.IsTruthy() != rv.IsTruthy()), nil
		case ExprArithmetic:
			return arithmetic(e.Op, lv, rv)
		}
		order := compareValues(lv, rv)
		switch e.Op {
		case "<":
			return BoolVal(order < 0), nil
		case "<=":
			return BoolVal(order <= 0), nil
		case ">":
			return BoolVal(order > 0), nil
		case ">=":
			return BoolVal(order >= 0), nil
		}
		return IntVal(int64(order)), nil

	case ExprNegate:
		v, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return arithmetic("*", v, IntVal(-1))

	case ExprAssign:
		old, exists := scope[e.Name]
		if e.Op == "??=" && exists && !old.IsNull() {
			return old, nil
		}
		v, err := e.Right.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		switch e.Op {
		case "=", "??=":
		case ".=":
			parts, err := stringArgs([]Val{old, v}, 2)
			if err != nil {
				return NullVal(), err
			}
			v = StrVal(parts[0] + parts[1])
		default:
			if v, err = arithmetic(strings.TrimSuffix(e.Op, "="), old, v); err != nil {
				return NullVal(), err
			}
		}
		scope[e.Name] = v
		return v, nil

	case ExprStep:
		old, ok := scope[e.Name]
		if !ok {
			return NullVal(), NewError(fmt.Sprintf("Undefined variable $%s", e.Name))
		}
		v, err := arithmetic(e.Op[:1], old, IntVal(1))
		if err != nil {
			return NullVal(), err
		}
		scope[e.Name] = v
		if e.Strict { // prefix form returns the new value
			return v, nil
		}
		return old, nil

	case ExprConstant:
		if class, name, ok := strings.Cut(e.Name, "::"); ok {
			class = env.className(class)
			if strings.EqualFold(name, "class") {
				return StrVal(class), nil
			}
			for _, key := range []string{class + "::" + name, class[strings.LastIndex(class, "\\")+1:] + "::" + name} {
				if v, ok := env.Constants[key]; ok {
					return v, nil
				}
			}
		}
		if v, ok := env.Constants[e.Name]; ok {
			return v, nil
		}
		if n, ok := builtinConstants[e.Name]; ok {
			return IntVal(n), nil
		}
		return NullVal(), NewError(fmt.Sprintf("Undefined constant \"%s\"", e.Name))

	case ExprCondition:
		fn, ok := env.Conditions[e.Name]
		if !ok {
			return NullVal(), NewError(fmt.Sprintf("Undefined condition @%s", e.Name))
		}
		vals, err := evalAll(e.Args, scope, env)
		if err != nil {
			return NullVal(), err
		}
		return fn(vals)
	}

	return NullVal(), NewError("Unknown expression kind")
}

func (e *Expr) evalQuiet(scope Scope, env Env) (Val, bool, error) {
	switch e.Kind {
	case ExprProperty:
		base, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil || !ok {
			return NullVal(), false, err
		}
		v, found, _ := property(base, e.Name)
		return v, found, nil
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
		case KindObject:
			v, found := baseVal.Obj.Property(key.String())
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
	case CastFloat:
		if v.Kind == KindStr {
			f, _ := strconv.ParseFloat(strings.TrimSpace(v.Str), 64)
			return FloatVal(f), nil
		}
		if v.Kind == KindFloat {
			return v, nil
		}
		return FloatVal(float64(ToPHPInt(v))), nil
	case CastArray:
		switch v.Kind {
		case KindArray:
			return v, nil
		case KindNull:
			return ArrayVal(nil), nil
		}
		return list([]Val{v}), nil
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
	if env.Translate == nil {
		out, err := phpSprintf(msg, args)
		return StrVal(out), err
	}
	formatArgs := make([]any, len(args))
	for i, arg := range args {
		if formatArgs[i], err = formatArg(arg); err != nil {
			return NullVal(), err
		}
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

func evalAll(args []*Expr, scope Scope, env Env) ([]Val, error) {
	vals := make([]Val, len(args))
	for i, arg := range args {
		v, err := arg.Eval(scope, env)
		if err != nil {
			return nil, err
		}
		vals[i] = v
	}
	return vals, nil
}

func callFunction(name string, vals []Val, env Env) (Val, error) {
	if fn, ok := env.Functions[name]; ok {
		return fn(vals)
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

	case "__", "trans":
		if len(vals) == 1 {
			return translate(env, vals[0])
		}
		if len(vals) == 2 && vals[1].Kind == KindArray {
			return translateArgs(env, vals[0], arrayValues(vals[1]))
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

	if b, ok := builtins[strings.ToLower(name)]; ok && len(vals) >= b.min {
		return b.fn(vals, env)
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

func callStatic(class, method string, vals []Val, env Env) (Val, error) {
	class = env.className(class)
	short := class[strings.LastIndex(class, "\\")+1:]
	for _, key := range []string{class + "::" + method, short + "::" + method} {
		if fn, ok := env.Statics[key]; ok {
			return fn(vals)
		}
	}
	if b, ok := builtinStatics[short+"::"+method]; ok && len(vals) >= b.min {
		return b.fn(vals, env)
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method %s::%s()", class, method))
}

// property reads $base->name. found reports whether it exists, ok whether base
// is something that has properties at all.
func property(base Val, name string) (v Val, found, ok bool) {
	switch base.Kind {
	case KindObject:
		v, found = base.Obj.Property(name)
		return v, found, true
	case KindArray:
		// Data given as a map or struct is read like an object.
		v, found = base.Get(KeyFromName(name))
		return v, found, true
	case KindDate:
		if name == "timestamp" {
			return IntVal(base.Date.Time.Unix()), true, true
		}
	}
	return NullVal(), false, false
}

func typeName(v Val) string {
	return [...]string{"null", "bool", "int", "float", "string", "array", "object", "object"}[v.Kind]
}

func callMethod(e *Expr, scope Scope, env Env) (Val, error) {
	tv, err := e.Left.Eval(scope, env)
	if err != nil {
		return NullVal(), err
	}
	if tv.IsNull() && e.NullSafe {
		return NullVal(), nil
	}
	method := e.Method
	vals, err := evalAll(e.Args, scope, env)
	if err != nil {
		return NullVal(), err
	}
	switch tv.Kind {
	case KindObject:
		if m, ok := tv.Obj.(Methods); ok {
			return m.Call(method, vals)
		}
		return NullVal(), NewError(fmt.Sprintf("Call to undefined method %s()", method))
	case KindArray:
		return arrayMethod(tv, method, vals)
	case KindDate:
	default:
		return NullVal(), NewError(fmt.Sprintf("Call to a member function %s() on %s", method, typeName(tv)))
	}

	format := func(layout string) (Val, error) {
		out, err := tv.Date.Format(layout)
		return StrVal(out), err
	}
	switch method {
	case "format":
		if len(vals) == 1 {
			layout, err := vals[0].ToPHPString()
			if err != nil {
				return NullVal(), err
			}
			return format(layout)
		}
	case "toDateString":
		return format("Y-m-d")
	case "toDateTimeString":
		return format("Y-m-d H:i:s")
	case "isPast":
		return BoolVal(tv.Date.Time.Before(env.Now.Time)), nil
	case "isFuture":
		return BoolVal(tv.Date.Time.After(env.Now.Time)), nil
	case "diffForHumans":
		switch {
		case len(vals) == 0:
			return StrVal(diffForHumans(tv.Date, env.Now, true)), nil
		case len(vals) == 1 && vals[0].Kind == KindDate:
			return StrVal(diffForHumans(tv.Date, vals[0].Date, false)), nil
		}
	case "diffInDays":
		if len(vals) == 2 && vals[0].Kind == KindDate && vals[1].IsTruthy() {
			return IntVal(tv.Date.WholeDaysBetween(vals[0].Date)), nil
		}
	}
	return NullVal(), NewError(fmt.Sprintf("Call to undefined method Carbon\\Carbon::%s()", method))
}

// numericValue reads v as a PHP number when it is one.
func numericValue(v Val) (Val, bool) {
	switch v.Kind {
	case KindNull:
		return IntVal(0), true
	case KindBool:
		return IntVal(ToPHPInt(v)), true
	case KindInt, KindFloat:
		return v, true
	case KindStr:
		text := strings.TrimSpace(v.Str)
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return IntVal(n), true
		}
		if f, err := strconv.ParseFloat(text, 64); err == nil && !strings.ContainsAny(text, "xXnNiI_") {
			return FloatVal(f), true
		}
	}
	return NullVal(), false
}

func toNumber(v Val) (Val, error) {
	if n, ok := numericValue(v); ok {
		return n, nil
	}
	return NullVal(), NewError("Unsupported operand types: " + typeName(v) + " is not a number")
}

func arithmetic(op string, left, right Val) (Val, error) {
	l, err := toNumber(left)
	if err != nil {
		return NullVal(), err
	}
	r, err := toNumber(right)
	if err != nil {
		return NullVal(), err
	}
	switch op {
	case "|":
		return IntVal(ToPHPInt(l) | ToPHPInt(r)), nil
	case "&":
		return IntVal(ToPHPInt(l) & ToPHPInt(r)), nil
	}
	if op == "%" {
		if ToPHPInt(r) == 0 {
			return NullVal(), NewError("Modulo by zero")
		}
		return IntVal(ToPHPInt(l) % ToPHPInt(r)), nil
	}
	lf, _ := l.asFloat64()
	rf, _ := r.asFloat64()
	ints := l.Kind == KindInt && r.Kind == KindInt
	switch op {
	case "+":
		if ints {
			return IntVal(l.Int + r.Int), nil
		}
		return FloatVal(lf + rf), nil
	case "-":
		if ints {
			return IntVal(l.Int - r.Int), nil
		}
		return FloatVal(lf - rf), nil
	case "*":
		if ints {
			return IntVal(l.Int * r.Int), nil
		}
		return FloatVal(lf * rf), nil
	case "/":
		if rf == 0 {
			return NullVal(), NewError("Division by zero")
		}
		if ints && l.Int%r.Int == 0 {
			return IntVal(l.Int / r.Int), nil
		}
		return FloatVal(lf / rf), nil
	}
	return NullVal(), NewError("Unsupported operator " + op)
}

// compareValues orders two values like PHP <=>.
func compareValues(a, b Val) int {
	if a.Kind == KindDate && b.Kind == KindDate {
		return a.Date.Time.Compare(b.Date.Time)
	}
	if a.Kind == KindBool || b.Kind == KindBool || a.Kind == KindNull || b.Kind == KindNull {
		if a.Kind == KindStr || b.Kind == KindStr {
			if a.Kind == KindNull || b.Kind == KindNull {
				as, _ := a.ToPHPString()
				bs, _ := b.ToPHPString()
				return strings.Compare(as, bs)
			}
		}
		return cmp.Compare(boolInt(a.IsTruthy()), boolInt(b.IsTruthy()))
	}
	an, aok := numericValue(a)
	bn, bok := numericValue(b)
	if aok && bok {
		af, _ := an.asFloat64()
		bf, _ := bn.asFloat64()
		return cmp.Compare(af, bf)
	}
	if a.Kind == KindArray && b.Kind == KindArray {
		return cmp.Compare(len(a.Array), len(b.Array))
	}
	as, _ := a.ToPHPString()
	bs, _ := b.ToPHPString()
	return strings.Compare(as, bs)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
