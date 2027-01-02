package blade

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/bits"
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
	// Components back class based <x-name> components.
	Components map[string]Component
	// Environment is what @env and @production test; empty means "production".
	Environment string
	// NoDoubleEncode makes {{ }} leave existing HTML entities as they are,
	// like Blade::withoutDoubleEncoding.
	NoDoubleEncode bool

	state   *renderState
	calls   *int              // depth of closure calls, shared by all closures
	level   int               // of nesting, see maxLevel
	current *int              // the level of the last expression, where a closure goes on
	imports map[string]string // `use` statements of the view being rendered
	closure *closure          // the closure being run
}

// className resolves a name that the view imported with `use`.
func (env Env) className(name string) string {
	if full, ok := env.imports[name]; ok {
		return full
	}
	return name
}

// imported resolves a name imported with `use function` or `use const`: the
// full name if it is registered, else the short one.
func imported[V any](env Env, kind, name string, registered map[string]V) string {
	full, ok := env.imports[kind+" "+name]
	if !ok {
		return name
	}
	if _, ok := registered[full]; ok {
		return full
	}
	return full[strings.LastIndex(full, "\\")+1:]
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
	ExprInvoke
	ExprClosure
	ExprInstanceOf
	ExprNew
	ExprSilence
	ExprMatch
	ExprSpread
)

// CastKind identifies a PHP type cast.
type CastKind uint8

const (
	CastInt CastKind = iota
	CastString
	CastBool
	CastFloat
	CastArray
	CastObject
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
	Member     *Expr  // computed name: $$name, $a->$name, $a->{...}
	Params     []Param
	Captures   []string // nil captures the whole scope
	Statements []Statement
	Arms       []Arm
	unused     bool // a method call whose result nothing reads
}

// Arm is one arm of a match expression; nil Conditions is default.
type Arm struct {
	Conditions []*Expr
	Result     *Expr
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
	"===", "!==", "<=>", "??=", "?->", "...", "??", "&&", "||", "==", "!=", "<>", "<=", ">=", "=>", "->", "::",
	"++", "--", "+=", "-=", ".=", "*=", "/=",
	"|", "&", "{", "}", "@", "(", ")", "[", "]", ",", "?", ":", "!", ".", "-", "+", "*", "/", "%", "<", ">", "=", ";",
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
				if i+1 < len(chars) && (chars[i+1] == '$' || chars[i+1] == '{') {
					tokens = append(tokens, token{kind: tokOp, str: "$"})
					i++
					continue
				}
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
		if (ch >= '0' && ch <= '9') || (ch == '.' && i+1 < len(chars) && chars[i+1] >= '0' && chars[i+1] <= '9') {
			numStr, next := takeWhile(chars, i, func(r rune) bool {
				return (r >= '0' && r <= '9') || r == '.'
			})
			octal := len(numStr) > 1 && numStr[0] == '0' && !strings.Contains(numStr, ".")
			base := 10
			if octal {
				base = 8
			}
			n, intErr := strconv.ParseInt(numStr, base, 64)
			if intErr == nil {
				tokens = append(tokens, token{kind: tokInt, intV: n})
			} else if octal {
				return nil, NewError(fmt.Sprintf("Invalid numeric literal in `%s`", source))
			} else { // too large for an integer, or with a fraction
				f, err := strconv.ParseFloat(numStr, 64)
				if err != nil {
					return nil, NewError(fmt.Sprintf("Bad number in `%s`", source))
				}
				tokens = append(tokens, token{kind: tokFloat, fltV: f})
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
				case 'v', 'e', 'f':
					b.WriteByte(map[rune]byte{'v': '\v', 'e': 0x1b, 'f': '\f'}[next])
					i += 2
					continue
				case 'u':
					if i+2 >= len(chars) || chars[i+2] != '{' {
						break
					}
					digits, end := takeWhile(chars, i+3, func(r rune) bool { return r != '}' && r != quote })
					code, err := strconv.ParseUint(digits, 16, 32)
					if err != nil || code > unicode.MaxRune || end >= len(chars) || chars[end] != '}' {
						return "", nil, 0, NewError(fmt.Sprintf("Invalid UTF-8 codepoint escape sequence in `%s`", source))
					}
					b.WriteRune(rune(code))
					i = end + 1
					continue
				}
				if code, end, ok := byteEscape(chars, i+1); ok {
					b.WriteByte(code)
					i = end
					continue
				}
			}
		}
		if quote == '"' && ch == '$' && i+1 < len(chars) && isNameStart(chars[i+1]) {
			// "$name", "$name[key]", "$name->property" and "$name?->property"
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
			case end+3 < len(chars) && string(chars[end:end+3]) == "?->" && isNameStart(chars[end+3]):
				prop, after := takeWhile(chars, end+3, isName)
				code, end = code+"?->"+prop, after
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

// byteEscape reads the octal or `x41` digits after a backslash.
func byteEscape(chars []rune, start int) (code byte, end int, ok bool) {
	base, most := 8, 3
	if chars[start] == 'x' {
		base, most, start = 16, 2, start+1
	}
	n, end := 0, start
	for ; end < len(chars) && end-start < most; end++ {
		digit, err := strconv.ParseUint(string(chars[end]), base, 8)
		if err != nil {
			break
		}
		n = n*base + int(digit)
	}
	return byte(n), end, end > start
}

// ---- parser ----

// Parse parses a PHP expression string into an Expr AST.
func Parse(source string) (*Expr, error) { return parseAt(source, 0) }

func parseAt(source string, depth int) (*Expr, error) {
	tokens, err := lex(source)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens, source: source, depth: depth}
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
	tokens, err := lex(source)
	if err != nil {
		return nil, "", false, "", nil, err
	}
	return foreachTokens(tokens, source)
}

func foreachTokens(tokens []token, source string) (iterable *Expr, keyVar string, hasKey bool, valVar string, bindings []Binding, err error) {
	fail := func(e error) (*Expr, string, bool, string, []Binding, error) {
		if e == nil {
			e = NewError(fmt.Sprintf("Unsupported @foreach `%s`", source))
		}
		return nil, "", false, "", nil, e
	}
	split := -1
	for i, tok := range tokens {
		if tok.kind == tokIdent && strings.EqualFold(tok.str, "as") {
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
	if p.eatOp("&") {
		return fail(p.err("by-reference variables are not supported"))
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
	depth  int
}

// A stack overflow ends the whole Go program, so nesting has a limit.
const (
	maxNesting = 10000 // of an expression, while it is parsed

	// Views, blocks, statements, closures and expressions share this limit, as
	// they share the stack. A value cannot be nested deeper either.
	maxLevel    = 10000
	blockLevels = 8 // what compiling a block counts for: it takes that much more stack
)

var errTooDeep = NewError("The template is nested too deeply")

// checked reports a value that is nested too deeply to compare or print.
func checked(v Val, err error) (Val, error) {
	if err == nil && v.nested > maxLevel {
		return NullVal(), NewError("The array is nested too deeply")
	}
	return v, err
}

// enter counts one level of nesting, until the returned function is called.
func (p *parser) enter() (func(), error) {
	if p.depth >= maxNesting {
		return nil, NewError("The PHP is nested too deeply")
	}
	p.depth++
	return func() { p.depth-- }, nil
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
	leave, err := p.enter()
	if err != nil {
		return nil, err
	}
	defer leave()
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
			switch {
			case left.Kind == ExprVar || left.Kind == ExprIndex || left.Kind == ExprProperty:
			case tok.str == "=" && (left.Kind == ExprArray || (left.Kind == ExprCall && strings.EqualFold(left.Name, "list"))):
			default:
				return nil, p.err("only variables, array elements and properties can be assigned to")
			}
			p.pos++
			right, err := p.expression(powAssign)
			if err != nil {
				return nil, err
			}
			left = &Expr{Kind: ExprAssign, Name: left.Name, Left: left, Op: tok.str, Right: right}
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
	"float": CastFloat, "double": CastFloat, "array": CastArray, "object": CastObject,
}

func (p *parser) unary() (*Expr, error) {
	leave, err := p.enter()
	if err != nil {
		return nil, err
	}
	defer leave()
	if p.eatOp("@") {
		inner, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &Expr{Kind: ExprSilence, Left: inner}, nil
	}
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
			target, err := p.postfix()
			if err != nil {
				return nil, err
			}
			if target.Kind != ExprVar && target.Kind != ExprIndex && target.Kind != ExprProperty {
				return nil, p.err("only a variable can be incremented")
			}
			return &Expr{Kind: ExprStep, Name: target.Name, Left: target, Op: op, Strict: true}, nil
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
	expr, err := p.postfix()
	if err != nil || !p.eatWord("instanceof") {
		return expr, err
	}
	tok, err := p.next()
	if err != nil || (tok.kind != tokIdent && tok.kind != tokVar) {
		return nil, p.err("instanceof needs a class name")
	}
	node := &Expr{Kind: ExprInstanceOf, Left: expr, Class: strings.TrimLeft(tok.str, "\\")}
	if tok.kind == tokVar {
		node.Class, node.Right = "", &Expr{Kind: ExprVar, Name: tok.str}
	}
	return node, nil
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
			if p.eatOp("]") { // $a[] = ...
				expr = &Expr{Kind: ExprIndex, Left: expr, NullSafe: nullSafe}
				continue
			}
			idx, err := p.expression(0)
			if err != nil {
				return nil, err
			}
			if err := p.expectOp("]"); err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprIndex, Left: expr, Right: idx, NullSafe: nullSafe}
		case p.eatOp("->") || p.peekNullSafe(&nullSafe):
			name := ""
			var member *Expr
			tok, err := p.next()
			switch {
			case err != nil:
				return nil, p.err("a property or method name is missing")
			case tok.kind == tokIdent:
				name = tok.str
			case tok.kind == tokVar:
				member = &Expr{Kind: ExprVar, Name: tok.str}
			case tok.kind == tokOp && tok.str == "{":
				if member, err = p.expression(0); err != nil {
					return nil, err
				}
				if err := p.expectOp("}"); err != nil {
					return nil, err
				}
			default:
				return nil, p.err("a property or method name is missing")
			}
			if !p.eatOp("(") {
				expr = &Expr{Kind: ExprProperty, Left: expr, Name: name, Member: member, NullSafe: nullSafe}
				continue
			}
			args, err := p.arguments()
			if err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprMethod, Left: expr, Method: name, Member: member, Args: args, NullSafe: nullSafe}
		case (expr.Kind == ExprVar || expr.Kind == ExprIndex || expr.Kind == ExprProperty || expr.Kind == ExprInvoke ||
			expr.Kind == ExprClosure) && p.eatOp("("):
			args, err := p.arguments()
			if err != nil {
				return nil, err
			}
			expr = &Expr{Kind: ExprInvoke, Left: expr, Args: args, NullSafe: nullSafe}
		case (expr.Kind == ExprVar || expr.Kind == ExprIndex || expr.Kind == ExprProperty) && p.eatOp("::"):
			tok, err := p.next()
			if err != nil || tok.kind != tokIdent {
				return nil, p.err("a static method name is missing")
			}
			node := &Expr{Kind: ExprStaticCall, Left: expr, Method: tok.str}
			if p.eatOp("(") {
				if node.Args, err = p.arguments(); err != nil {
					return nil, err
				}
			} else if !strings.EqualFold(tok.str, "class") {
				return nil, p.err("only ::class and static methods can be read from a variable")
			}
			expr = node
		case expr.Kind == ExprVar && p.eatOp("++"):
			expr = &Expr{Kind: ExprStep, Name: expr.Name, Left: expr, Op: "++"}
		case expr.Kind == ExprVar && p.eatOp("--"):
			expr = &Expr{Kind: ExprStep, Name: expr.Name, Left: expr, Op: "--"}
		case (expr.Kind == ExprIndex || expr.Kind == ExprProperty) && p.eatOp("++"):
			expr = &Expr{Kind: ExprStep, Left: expr, Op: "++"}
		case (expr.Kind == ExprIndex || expr.Kind == ExprProperty) && p.eatOp("--"):
			expr = &Expr{Kind: ExprStep, Left: expr, Op: "--"}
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
		if p.pos+1 < len(p.tokens) && p.tokens[p.pos].kind == tokIdent && p.tokens[p.pos+1].kind == tokOp && p.tokens[p.pos+1].str == ":" {
			return nil, p.err("named arguments are not supported")
		}
		spread := p.eatOp("...")
		arg, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		if spread {
			arg = &Expr{Kind: ExprSpread, Left: arg}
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
				if piece, err = parseAt(part.source, p.depth); err != nil {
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
		if tok.str == "&" {
			return nil, p.err("by-reference variables are not supported")
		}
		if tok.str == "$" { // $$name and ${...}
			if p.eatOp("{") {
				member, err := p.expression(0)
				if err != nil {
					return nil, err
				}
				return &Expr{Kind: ExprVar, Member: member}, p.expectOp("}")
			}
			inner, err := p.primary()
			if err != nil || inner.Kind != ExprVar {
				return nil, p.err("a variable name is missing")
			}
			return &Expr{Kind: ExprVar, Member: inner}, nil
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
		if p.eatOp(",") { // a skipped position of [, $b] = ...
			items = append(items, ArrayItem{})
			continue
		}
		spread := p.eatOp("...")
		first, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		if spread {
			items = append(items, ArrayItem{Value: &Expr{Kind: ExprSpread, Left: first}})
		} else if p.eatOp("=>") {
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
	case "fn":
		return p.closureExpression(true)
	case "function":
		return p.closureExpression(false)
	case "static":
		if p.eatWord("fn") {
			return p.closureExpression(true)
		}
		if p.eatWord("function") {
			return p.closureExpression(false)
		}
	case "new":
		tok, err := p.next()
		if err != nil || tok.kind != tokIdent {
			return nil, p.err("`new` needs a class name")
		}
		node := &Expr{Kind: ExprNew, Class: strings.TrimLeft(tok.str, "\\")}
		if p.eatOp("(") {
			if node.Args, err = p.arguments(); err != nil {
				return nil, err
			}
		}
		return node, nil
	case "match":
		if p.peekWord("(") {
			return p.match()
		}
	}

	if p.eatOp("::") {
		tok, err := p.next()
		if err != nil || (tok.kind != tokIdent && tok.kind != tokVar) {
			return nil, p.err("a static method name is missing")
		}
		class := strings.TrimLeft(name, "\\")
		if tok.kind == tokVar { // a static property, read from Env.Constants
			return &Expr{Kind: ExprConstant, Name: class + "::$" + tok.str}, nil
		}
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

// match parses `(subject) { a, b => c, default => d }`.
func (p *parser) match() (*Expr, error) {
	subject, err := p.condition()
	if err != nil {
		return nil, err
	}
	e := &Expr{Kind: ExprMatch, Left: subject}
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	for !p.eatOp("}") {
		var arm Arm
		if !p.eatWord("default") {
			for {
				cond, err := p.expression(0)
				if err != nil {
					return nil, err
				}
				arm.Conditions = append(arm.Conditions, cond)
				if !p.eatOp(",") || p.peekWord("=>") {
					break
				}
			}
		}
		if err := p.expectOp("=>"); err != nil {
			return nil, err
		}
		if arm.Result, err = p.expression(0); err != nil {
			return nil, err
		}
		e.Arms = append(e.Arms, arm)
		if !p.eatOp(",") {
			return e, p.expectOp("}")
		}
	}
	return e, nil
}

// ---- evaluation ----

// Eval evaluates the expression in scope and env.
func (e *Expr) Eval(scope Scope, env Env) (Val, error) {
	if e.Kind == ExprLit {
		return e.Lit, nil
	}
	if env.level++; env.level > maxLevel {
		return NullVal(), errTooDeep
	}
	if env.current == nil {
		env.calls, env.current = new(int), new(int)
	}
	*env.current = env.level
	switch e.Kind {
	case ExprVar:
		name, err := e.variableName(scope, env)
		if err != nil {
			return NullVal(), err
		}
		val, ok := scope[name]
		if !ok {
			return NullVal(), NewError(fmt.Sprintf("Undefined variable $%s", name))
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
		if e.Right == nil {
			return NullVal(), NewError("Cannot use [] for reading")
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
		if baseVal.Kind == KindStr {
			v, ok := stringOffset(baseVal.Str, idxVal)
			if !ok {
				return NullVal(), NewError(fmt.Sprintf("Uninitialized string offset %s", quoteKey(key)))
			}
			return v, nil
		}
		return NullVal(), nil

	case ExprArray:
		entries := make([]Entry, 0, len(e.ArrayItems))
		next, numbered := IntKey(0), false
		positions := map[Key]int{}
		put := func(key Key, val Val) {
			if key.IsInt && (!numbered || key.Int >= next.Int) {
				next, numbered = IntKey(key.Int+1), true
			}
			if i, ok := positions[key]; ok {
				entries[i].Val = val
				return
			}
			positions[key] = len(entries)
			entries = append(entries, Entry{Key: key, Val: val})
		}
		for _, item := range e.ArrayItems {
			if item.Value == nil {
				return NullVal(), NewError("Cannot use empty array elements in arrays")
			}
			if item.Value.Kind == ExprSpread {
				spread, err := item.Value.Left.Eval(scope, env)
				if err != nil {
					return NullVal(), err
				}
				more, ok := entriesOf(spread)
				if !ok {
					return NullVal(), NewError("Only arrays can be unpacked")
				}
				for _, entry := range more {
					if entry.Key.IsInt {
						entry.Key = next
					}
					put(entry.Key, entry.Val)
				}
				continue
			}
			val, err := item.Value.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			if item.Key != nil {
				kv, err := item.Key.Eval(scope, env)
				if err != nil {
					return NullVal(), err
				}
				key, err := KeyFromVal(kv)
				if err != nil {
					return NullVal(), err
				}
				put(key, val)
				continue
			}
			put(next, val)
		}
		return checked(ArrayVal(entries), nil)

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
		return checked(callFunction(imported(env, "function", e.Name, env.Functions), vals, env))

	case ExprStaticCall:
		vals, err := evalAll(e.Args, scope, env)
		if err != nil {
			return NullVal(), err
		}
		if e.Left == nil {
			return checked(callStatic(e.Class, e.Method, vals, env))
		}
		on, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return checked(staticOn(on, e.Method, vals, env))

	case ExprMethod:
		v, _, err := callMethod(e, scope, env)
		return checked(v, err)

	case ExprProperty:
		base, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if base.IsNull() && e.NullSafe {
			return NullVal(), nil
		}
		name, err := e.memberName(e.Name, scope, env)
		if err != nil {
			return NullVal(), err
		}
		v, _, ok := property(base, name)
		if !ok {
			return NullVal(), NewError(fmt.Sprintf("Attempt to read property %q on %s", name, typeName(base)))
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
		switch e.Op {
		case "<":
			return BoolVal(compareValues(lv, rv) < 0), nil
		case "<=":
			return BoolVal(compareValues(lv, rv) <= 0), nil
		case ">": // PHP swaps the operands, which matters for arrays that have no order
			return BoolVal(compareValues(rv, lv) < 0), nil
		case ">=":
			return BoolVal(compareValues(rv, lv) <= 0), nil
		}
		return IntVal(int64(compareValues(lv, rv))), nil

	case ExprNegate:
		v, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		return arithmetic("*", v, IntVal(-1))

	case ExprAssign:
		if e.Left.Kind == ExprArray || e.Left.Kind == ExprCall { // [$a, $b] = ...
			v, err := e.Right.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			return v, assignList(e.Left, scope, env, v)
		}
		return assign(e.Left, scope, env, func(old Val, exists bool) (Val, error) {
			if e.Op == "??=" && exists && !old.IsNull() {
				return old, nil
			}
			v, err := e.Right.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			switch e.Op {
			case "=", "??=":
				return v, nil
			case ".=":
				parts, err := stringArgs([]Val{old, v}, 2)
				if err != nil {
					return NullVal(), err
				}
				return StrVal(parts[0] + parts[1]), nil
			}
			return arithmetic(strings.TrimSuffix(e.Op, "="), old, v)
		})

	case ExprStep:
		var before Val
		after, err := assign(e.Left, scope, env, func(old Val, exists bool) (Val, error) {
			if !exists && e.Left.Kind == ExprVar {
				return NullVal(), NewError(fmt.Sprintf("Undefined variable $%s", e.Name))
			}
			before = old
			switch {
			case old.Kind == KindBool:
				return NullVal(), NewError("Increment on type bool has no effect")
			case old.IsNull() && e.Op == "--":
				return old, nil
			}
			return arithmetic(e.Op[:1], old, IntVal(1))
		})
		if err != nil {
			return NullVal(), err
		}
		if e.Strict { // prefix form returns the new value
			return after, nil
		}
		return before, nil

	case ExprInvoke:
		target, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		if target.IsNull() && e.NullSafe {
			return NullVal(), nil
		}
		vals, err := evalAll(e.Args, scope, env)
		if err != nil {
			return NullVal(), err
		}
		return checked(invoke(target, vals, env))

	case ExprClosure:
		captured := scope
		if e.Captures != nil {
			captured = Scope{}
			for _, name := range e.Captures {
				captured[name] = scope[name]
			}
		} else if e.Left == nil {
			captured = Scope{}
		}
		v := ObjectVal(&closure{expr: e, captured: maps.Clone(captured), env: env})
		for _, value := range captured {
			v.nested = max(v.nested, value.nested+1)
		}
		return checked(v, nil)

	case ExprInstanceOf:
		v, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil || !ok {
			return BoolVal(false), err
		}
		class := env.className(e.Class)
		if e.Right != nil {
			name, err := e.Right.Eval(scope, env)
			if err != nil {
				return NullVal(), err
			}
			if class, err = name.ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		return instanceOf(v, class)

	case ExprNew:
		vals, err := evalAll(e.Args, scope, env)
		if err != nil {
			return NullVal(), err
		}
		return checked(construct(env.className(e.Class), vals, env))

	case ExprSilence:
		v, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil || !ok {
			return NullVal(), err
		}
		return v, nil

	case ExprMatch:
		subject, err := e.Left.Eval(scope, env)
		if err != nil {
			return NullVal(), err
		}
		var fallback *Expr
		for _, arm := range e.Arms {
			if arm.Conditions == nil {
				fallback = arm.Result
				continue
			}
			for _, cond := range arm.Conditions {
				v, err := cond.Eval(scope, env)
				if err != nil {
					return NullVal(), err
				}
				if subject.StrictEq(v) {
					return arm.Result.Eval(scope, env)
				}
			}
		}
		if fallback != nil {
			return fallback.Eval(scope, env)
		}
		return NullVal(), NewError("Unhandled match case")

	case ExprSpread:
		return NullVal(), NewError("Cannot unpack here")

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
		constant := imported(env, "const", e.Name, env.Constants)
		if v, ok := env.Constants[constant]; ok {
			return v, nil
		}
		if n, ok := builtinConstants[constant]; ok {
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
	if env.level++; env.level > maxLevel {
		return NullVal(), false, errTooDeep
	}
	switch e.Kind {
	case ExprProperty:
		base, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil || !ok {
			return NullVal(), false, err
		}
		name, err := e.memberName(e.Name, scope, env)
		if err != nil {
			return NullVal(), false, err
		}
		v, found, _ := property(base, name)
		return v, found, nil
	case ExprVar:
		name, err := e.variableName(scope, env)
		if err != nil {
			return NullVal(), false, err
		}
		val, ok := scope[name]
		return val, ok, nil
	case ExprIndex:
		baseVal, ok, err := e.Left.evalQuiet(scope, env)
		if err != nil || !ok || e.Right == nil {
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
			v, found := stringOffset(baseVal.Str, idxVal)
			return v, found, nil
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

// stringOffset is $text[index]: one byte, counted from the end if negative.
func stringOffset(text string, index Val) (Val, bool) {
	n, ok := numericValue(index)
	if index.Kind == KindBool || index.Kind == KindFloat {
		n, ok = IntVal(ToPHPInt(index)), true
	}
	if !ok || n.Kind != KindInt {
		return NullVal(), false
	}
	if n.Int < 0 {
		n.Int += int64(len(text))
	}
	if n.Int < 0 || n.Int >= int64(len(text)) {
		return NullVal(), false
	}
	return StrVal(text[n.Int : n.Int+1]), true
}

func quoteKey(k Key) string {
	if k.IsInt {
		return strconv.FormatInt(k.Int, 10)
	}
	return fmt.Sprintf("%q", k.Str)
}

var negativeNumber = regexp.MustCompile(`^[ \t\n\r\v\f]*-\.?[0-9]`)

func castValue(cast CastKind, v Val) (Val, error) {
	switch cast {
	case CastBool:
		return BoolVal(v.IsTruthy()), nil
	case CastObject:
		return v, nil // arrays are already read like objects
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
			n, _ := numberPrefix(v.Str)
			f, _ := n.asFloat64()
			if f == 0 && negativeNumber.MatchString(v.Str) {
				f = math.Copysign(0, -1)
			}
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
		return floatToInt(v.Float)
	case KindStr:
		n, _ := numberPrefix(v.Str)
		switch {
		case n.Kind != KindFloat || math.IsInf(n.Float, 0):
			return n.Int
		case n.Float >= math.MaxInt64: // text saturates, other than a float
			return math.MaxInt64
		case n.Float <= math.MinInt64:
			return math.MinInt64
		}
		return int64(n.Float)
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

// floatToInt mirrors PHP (int) $float: modulo 2^64, and 0 for INF and NAN.
func floatToInt(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if math.Abs(f) < 1<<62 {
		return int64(f)
	}
	f = math.Mod(f, 1<<64)
	if f < 0 {
		f += 1 << 64
	}
	return int64(uint64(f))
}

var phpNumber = regexp.MustCompile(`^[ \t\n\r\v\f]*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)`)

// numberPrefix reads the number at the start of text and returns the rest. It
// is the integer 0 if there is none.
func numberPrefix(text string) (Val, string) {
	match := phpNumber.FindStringSubmatchIndex(text)
	if match == nil {
		return IntVal(0), text
	}
	number, rest := text[match[2]:match[3]], text[match[1]:]
	if n, err := strconv.ParseInt(number, 10, 64); err == nil {
		return IntVal(n), rest
	}
	f, _ := strconv.ParseFloat(number, 64) // INF if it is out of range
	return FloatVal(f), rest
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
	vals := make([]Val, 0, len(args))
	for _, arg := range args {
		if arg.Kind == ExprSpread {
			v, err := arg.Left.Eval(scope, env)
			if err != nil {
				return nil, err
			}
			entries, ok := entriesOf(v)
			if !ok {
				return nil, NewError("Only arrays can be unpacked")
			}
			vals = append(vals, arrayValues(ArrayVal(entries))...)
			continue
		}
		v, err := arg.Eval(scope, env)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	return vals, nil
}

// assignList is `[$a, 'k' => $b] = value` and `list($a, $b) = value`.
func assignList(pattern *Expr, scope Scope, env Env, value Val) error {
	items := pattern.ArrayItems
	if pattern.Kind == ExprCall {
		items = make([]ArrayItem, len(pattern.Args))
		for i, arg := range pattern.Args {
			items[i] = ArrayItem{Value: arg}
		}
	}
	for i, item := range items {
		if item.Value == nil {
			continue
		}
		key := IntKey(int64(i))
		if item.Key != nil {
			k, err := item.Key.Eval(scope, env)
			if err != nil {
				return err
			}
			if key, err = KeyFromVal(k); err != nil {
				return err
			}
		}
		element, ok := value.Get(key)
		if !ok {
			return NewError("Undefined array key " + quoteKey(key))
		}
		if item.Value.Kind == ExprArray {
			if err := assignList(item.Value, scope, env, element); err != nil {
				return err
			}
			continue
		}
		if _, err := assign(item.Value, scope, env, func(Val, bool) (Val, error) { return element, nil }); err != nil {
			return err
		}
	}
	return nil
}

// Classed is implemented by objects that know which classes they are, for
// instanceof.
type Classed interface {
	InstanceOf(class string) bool
}

func instanceOf(v Val, class string) (Val, error) {
	short := class[strings.LastIndex(class, "\\")+1:]
	switch v.Kind {
	case KindObject:
		if c, ok := v.Obj.(Classed); ok {
			return BoolVal(c.InstanceOf(class)), nil
		}
		if _, ok := v.Obj.(*closure); ok {
			return BoolVal(short == "Closure"), nil
		}
		return NullVal(), NewError(fmt.Sprintf("instanceof %s: the value does not implement Classed", class))
	case KindDate:
		return BoolVal(short == "Carbon" || short == "CarbonInterface" || short == "DateTime" || short == "DateTimeInterface"), nil
	}
	return BoolVal(false), nil
}

// Named is implemented by objects that have a class name, for $object::class.
type Named interface {
	ClassName() string
}

// staticOn is $value::method(...) and $value::class.
func staticOn(on Val, method string, args []Val, env Env) (Val, error) {
	class := strings.EqualFold(method, "class")
	switch on.Kind {
	case KindStr:
		if class {
			return on, nil
		}
		return callStatic(on.Str, method, args, env)
	case KindObject:
		if class {
			if n, ok := on.Obj.(Named); ok {
				return StrVal(n.ClassName()), nil
			}
			return NullVal(), NewError("::class: the value does not implement Named")
		}
		if m, ok := on.Obj.(Methods); ok {
			return m.Call(method, args)
		}
	}
	return NullVal(), NewError(fmt.Sprintf("Cannot call %s::%s on %s", typeName(on), method, typeName(on)))
}

func construct(class string, args []Val, env Env) (Val, error) {
	short := class[strings.LastIndex(class, "\\")+1:]
	for _, key := range []string{class + "::__construct", short + "::__construct"} {
		if fn, ok := env.Statics[key]; ok {
			return fn(args)
		}
	}
	switch short {
	case "Carbon":
		return parseCarbon(args, env)
	case "HtmlString":
		text := ""
		if len(args) > 0 {
			var err error
			if text, err = args[0].ToPHPString(); err != nil {
				return NullVal(), err
			}
		}
		return HTMLVal(text), nil
	}
	return NullVal(), NewError(fmt.Sprintf("Class \"%s\" not found: register %s::__construct in Env.Statics", class, short))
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
		if err := sameLocale(name, 3, arg(vals, 2), env); err != nil {
			return NullVal(), err
		}
		if len(vals) == 1 {
			return translate(env, vals[0])
		}
		if len(vals) >= 2 && vals[1].Kind == KindArray {
			if isList(vals[1].Array) { // printf-style arguments
				return translateArgs(env, vals[0], arrayValues(vals[1]))
			}
			line, err := translate(env, vals[0])
			if err != nil {
				return NullVal(), err
			}
			text, err := replacePlaceholders(line.Str, vals[1].Array)
			return StrVal(text), err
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
			re, err := phpRegex(patStr, subjStr)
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

// phpRegex compiles a PCRE pattern that is to be used on subject.
func phpRegex(pattern, subject string) (*regexp.Regexp, error) {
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
	anchored := false
	for _, f := range runes[end+1:] {
		switch f {
		case 'i', 'm', 's', 'U':
			flags.WriteRune(f)
		case 'u', 'S', 'D', 'X', 'J':
		case 'A':
			anchored = true
		default:
			// These change nothing in a pattern without what they are about.
			if f == 'x' && !strings.ContainsAny(body, " \t\n\r\f\v#") || f == 'n' && !strings.Contains(body, "(") {
				continue
			}
			return nil, NewError(fmt.Sprintf("preg_replace(): the modifier '%c' is not supported", f))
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
	if anchored { // each match must begin where the one before it ends
		position := 0
		for _, match := range re.FindAllStringIndex(subject, -1) {
			if match[0] != position {
				return nil, NewError("preg_replace(): the modifier 'A' is not supported for this text")
			}
			position = match[1]
		}
	}
	return re, nil
}

// phpReplacement turns `$1`, `${1}` and `\1` into Go's `${1}`.
func phpReplacement(rep string) string {
	var out strings.Builder
	for i := 0; i < len(rep); {
		if match := backreference.FindStringSubmatch(rep[i:]); match != nil {
			group, _ := strconv.Atoi(match[1] + match[2]) // $01 is group 1
			fmt.Fprintf(&out, "${%d}", group)
			i += len(match[0])
			continue
		}
		if rep[i] == '\\' && i+1 < len(rep) && (rep[i+1] == '\\' || rep[i+1] == '$') {
			i++
		}
		if rep[i] == '$' {
			out.WriteByte('$')
		}
		out.WriteByte(rep[i])
		i++
	}
	return out.String()
}

var backreference = regexp.MustCompile(`^(?:[$\\](\d\d?)|\$\{(\d\d?)\})`)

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

// callMethod also returns the place of the collection that push() changed.
func callMethod(e *Expr, scope Scope, env Env) (Val, *Expr, error) {
	var tv Val
	var place *Expr
	var err error
	if e.Method == "push" || e.Member != nil { // the computed name may be push
		tv, place, err = pushTarget(e.Left, scope, env)
	} else {
		tv, err = e.Left.Eval(scope, env)
	}
	if err != nil {
		return NullVal(), nil, err
	}
	if tv.IsNull() && e.NullSafe {
		return NullVal(), nil, nil
	}
	method, err := e.memberName(e.Method, scope, env)
	if err != nil {
		return NullVal(), nil, err
	}
	vals, err := evalAll(e.Args, scope, env)
	if err != nil {
		return NullVal(), nil, err
	}
	switch tv.Kind {
	case KindObject:
		if m, ok := tv.Obj.(Methods); ok {
			v, err := m.Call(method, vals)
			return v, nil, err
		}
		return NullVal(), nil, NewError(fmt.Sprintf("Call to undefined method %s()", method))
	case KindArray:
		if method == "push" && place != nil {
			v, err := pushTo(place, vals, scope, env)
			return v, place, err
		}
		if method == "push" && e.unused {
			return NullVal(), nil, NewError("push() cannot change this value: put it in a variable first")
		}
		v, err := arrayMethod(tv, method, vals, env)
		return v, nil, err
	case KindDate:
		v, err := dateMethod(tv, method, vals, env)
		return v, nil, err
	}
	return NullVal(), nil, NewError(fmt.Sprintf("Call to a member function %s() on %s", method, typeName(tv)))
}

// pushTarget evaluates what push() is called on, and where that can be changed.
func pushTarget(e *Expr, scope Scope, env Env) (Val, *Expr, error) {
	if env.level++; env.level > maxLevel {
		return NullVal(), nil, errTooDeep
	}
	if e.Kind == ExprMethod { // ->push(1)->push(2) changes the same collection twice
		v, place, err := callMethod(e, scope, env)
		v, err = checked(v, err)
		return v, place, err
	}
	place, err := e.place(scope, env)
	if err != nil {
		return NullVal(), nil, err
	}
	if place != nil {
		e = place
	}
	v, err := e.Eval(scope, env)
	return v, place, err
}

// place is a variable, element or property with its keys evaluated, so that
// reading and then assigning it runs them once. It is nil for other expressions.
func (e *Expr) place(scope Scope, env Env) (*Expr, error) {
	if env.level++; env.level > maxLevel {
		return nil, errTooDeep
	}
	if e.Kind == ExprVar {
		name, err := e.variableName(scope, env)
		return &Expr{Kind: ExprVar, Name: name}, err
	}
	if e.Kind != ExprProperty && (e.Kind != ExprIndex || e.Right == nil) {
		return nil, nil
	}
	left, err := e.Left.place(scope, env)
	if err != nil || left == nil {
		return nil, err
	}
	out := &Expr{Kind: e.Kind, Left: left, NullSafe: e.NullSafe}
	if e.Kind == ExprProperty {
		out.Name, err = e.memberName(e.Name, scope, env)
		return out, err
	}
	key, err := e.Right.Eval(scope, env)
	out.Right = &Expr{Kind: ExprLit, Lit: key}
	return out, err
}

func pushTo(place *Expr, vals []Val, scope Scope, env Env) (Val, error) {
	root := place
	for root.Left != nil {
		root = root.Left
	}
	if env.closure != nil && env.closure.holds(root.Name, scope[root.Name]) {
		return NullVal(), NewError(fmt.Sprintf("push() in a closure cannot change $%s outside it", root.Name))
	}
	return assign(place, scope, env, func(old Val, _ bool) (Val, error) {
		if old.Kind != KindArray {
			return NullVal(), NewError("Call to a member function push() on " + typeName(old))
		}
		return old.pushed(vals), nil
	})
}

// markUnused marks the method call that gives the value of a statement.
func (e *Expr) markUnused() {
	switch e.Kind {
	case ExprMethod:
		e.unused = true
	case ExprAnd, ExprOr:
		e.Right.markUnused()
	case ExprSilence:
		e.Left.markUnused()
	case ExprTernary:
		if e.WhenTrue != nil {
			e.WhenTrue.markUnused()
		}
		e.WhenFalse.markUnused()
	}
}

func dateMethod(tv Val, method string, vals []Val, env Env) (Val, error) {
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
		if n, rest := numberPrefix(v.Str); len(rest) < len(v.Str) && strings.Trim(rest, " \t\n\r\v\f") == "" {
			return n, true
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
	case "|", "&":
		if left.Kind == KindStr && right.Kind == KindStr {
			return NullVal(), NewError("Unsupported operator " + op + " on two strings")
		}
		if op == "|" {
			return IntVal(ToPHPInt(left) | ToPHPInt(right)), nil
		}
		return IntVal(ToPHPInt(left) & ToPHPInt(right)), nil
	case "%":
		if ToPHPInt(right) == 0 {
			return NullVal(), NewError("Modulo by zero")
		}
		return IntVal(ToPHPInt(left) % ToPHPInt(right)), nil
	}
	lf, _ := l.asFloat64()
	rf, _ := r.asFloat64()
	ints := l.Kind == KindInt && r.Kind == KindInt
	switch op { // an integer result that does not fit becomes a float
	case "+":
		if n := l.Int + r.Int; ints && (n > l.Int) == (r.Int > 0) {
			return IntVal(n), nil
		}
		return FloatVal(lf + rf), nil
	case "-":
		if n := l.Int - r.Int; ints && (n < l.Int) == (r.Int > 0) {
			return IntVal(n), nil
		}
		return FloatVal(lf - rf), nil
	case "*":
		if ints {
			limit := uint64(math.MaxInt64)
			if (l.Int < 0) != (r.Int < 0) {
				limit++
			}
			if high, low := bits.Mul64(magnitude(l.Int), magnitude(r.Int)); high == 0 && low <= limit {
				return IntVal(l.Int * r.Int), nil
			}
		}
		return FloatVal(lf * rf), nil
	case "/":
		if rf == 0 {
			return NullVal(), NewError("Division by zero")
		}
		if ints && l.Int%r.Int == 0 && (l.Int != math.MinInt64 || r.Int != -1) {
			return IntVal(l.Int / r.Int), nil
		}
		return FloatVal(lf / rf), nil
	}
	return NullVal(), NewError("Unsupported operator " + op)
}

func magnitude(n int64) uint64 {
	if n < 0 {
		return -uint64(n)
	}
	return uint64(n)
}

// isObject reports a value that is an object in PHP, as an HtmlString is.
func isObject(v Val) bool { return v.Kind == KindObject || v.Kind == KindDate || v.Safe }

// tooLarge is the sign of an integer in text that does not fit in PHP's int, or 0.
func tooLarge(v, number Val) int {
	if v.Kind != KindStr || number.Kind != KindFloat || strings.ContainsAny(v.Str, ".eE") {
		return 0
	}
	return cmp.Compare(number.Float, 0)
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
	switch {
	case a.Kind == KindArray && b.Kind == KindArray:
		if len(a.Array) != len(b.Array) {
			return cmp.Compare(len(a.Array), len(b.Array))
		}
		at := b.finder()
		for i, entry := range a.Array {
			other, ok := at(i, entry.Key)
			if !ok {
				return 1
			}
			if order := compareValues(entry.Val, other); order != 0 {
				return order
			}
		}
		return 0
	case a.Kind == KindArray && !isObject(b), b.Kind == KindArray && isObject(a):
		return 1
	case a.Kind == KindArray || b.Kind == KindArray:
		return -1
	}
	an, aok := numericValue(a)
	bn, bok := numericValue(b)
	if aok && bok {
		if an.Kind == KindInt && bn.Kind == KindInt {
			return cmp.Compare(an.Int, bn.Int)
		}
		af, _ := an.asFloat64()
		bf, _ := bn.asFloat64()
		// Integers in text that are too large for PHP do not lose digits here.
		as, bs := tooLarge(a, an), tooLarge(b, bn)
		switch {
		case b.Kind == KindStr && as != 0 && bn.Kind == KindInt:
			return as
		case a.Kind == KindStr && bs != 0 && an.Kind == KindInt:
			return -bs
		case af != bf || a.Kind != KindStr || b.Kind != KindStr || (!math.IsInf(af, 0) && (as == 0 || as != bs)):
			return cmp.Compare(af, bf)
		}
	}
	as, aerr := a.ToPHPString()
	bs, berr := b.ToPHPString()
	if aerr != nil || berr != nil { // an object that has no text
		return 1
	}
	return strings.Compare(as, bs)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
