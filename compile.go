package blade

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// NodeKind identifies a compiled Blade AST node.
type NodeKind uint8

const (
	NodeText NodeKind = iota
	NodeEcho
	NodeIf
	NodeForeach
	NodeInclude
	NodeSection
	NodeYield
	NodeFor
	NodeStatements
	NodeDirective
	NodePush
	NodeStack
	NodeInject
	NodeComponent
	NodeClass
	NodeBreak
	NodeContinue
	NodeOnce
	NodeViewComponent
	NodeSlot
	NodeProps
	NodeAware
	NodeSwitch
	NodeWhile
	NodeEach
	NodeError
	NodeSession
)

// SectionMode says what ending a section does to content it already has.
type SectionMode uint8

const (
	SectionExtend    SectionMode = iota // @endsection, @stop, @show
	SectionOverwrite                    // @overwrite
	SectionAppend                       // @append
)

// IfBranch pairs a condition expression with its body nodes.
type IfBranch struct {
	Condition *Expr
	Body      []Node
}

// Binding is one variable of `@foreach($rows as [$a, 'key' => $b])`.
type Binding struct {
	Key Key
	Var string
}

// Attribute is one attribute of a component tag.
type Attribute struct {
	Name  string
	Expr  *Expr  // set for :name="expression" and for a bare name
	Value []Node // set for name="text", which may contain {{ }}
}

// Node is one element in a compiled Blade template.
type Node struct {
	Kind        NodeKind
	Text        string
	Expression  *Expr
	Raw         bool
	Branches    []IfBranch
	Otherwise   []Node // @else of @if, @empty of @forelse
	HasElse     bool
	Iterable    *Expr
	KeyVar      string
	HasKeyVar   bool
	ValueVar    string
	Body        []Node
	View        string // literal view name without its namespace
	ViewExpr    *Expr  // set when the view name is computed
	Data        *Expr
	Name        string // literal section, stack, directive, variable or component name
	NameExpr    *Expr  // set when a section or stack name is computed
	Show        bool
	Mode        SectionMode
	Prepend     bool  // @prepend, @prependOnce
	Once        bool  // @pushOnce, @prependOnce
	ID          *Expr // the id of @once and @pushOnce; nil means this place
	Destructure []Binding
	IfExists    bool    // @includeIf
	First       bool    // @includeFirst
	Isolated    bool    // @includeIsolated
	Args        []*Expr // arguments of a custom directive; init part of @for
	Step        []*Expr // step part of @for
	Statements  []Statement
	Attributes  []Attribute
}

// Template is a compiled Blade view.
type Template struct {
	Nodes       []Node
	Extends     string // parent view name without its namespace; empty if none
	ExtendsExpr *Expr  // set when the parent name is computed
	ExtendsData *Expr
	// Literal lists the names of "@name(" sequences that are not directives
	// and are printed as text, as Blade does. A program can use it to spot a
	// custom directive that it did not register.
	Literal []string
	// Imports holds the `use` statements of the view: name to class.
	Imports map[string]string

	// The PHP of the view ends with `?>`, which swallows the line break that
	// Laravel puts before the parent view.
	endsInTag bool
}

// Options tells the compiler about custom directives.
type Options struct {
	Directives []string // @name or @name(...) prints something
	Conditions []string // @name(...) ... @endname
}

// Blade directives that this package knows of but does not implement. A program
// can provide one of them in Env.Directives or Env.Conditions.
var unsupportedDirectives = []string{
	"endlang", "livewire", "livewirestyles", "livewirescripts", "vite", "vitereactrefresh", "dd", "dump", "can't",
	"cspnonce", "teleport", "endteleport", "persist", "endpersist", "volt", "endvolt",
}

// Compile parses a Blade template source into a Template AST.
func Compile(source string) (*Template, error) {
	return CompileWith(source, Options{})
}

// CompileWith is Compile for templates that use custom directives.
func CompileWith(source string, options Options) (*Template, error) {
	return compile(source, 0, options)
}

func compile(source string, level int, options Options) (*Template, error) {
	c := &compiler{source: stripComments(source), template: &Template{}, options: options, level: level}
	nodes, end, err := c.block(nil)
	if err != nil {
		return nil, err
	}
	if end != nil {
		return nil, NewError("Unexpected block terminator")
	}
	if c.template.Extends != "" || c.template.ExtendsExpr != nil {
		nodes = trimLeadingNewlines(nodes)
	}
	if len(nodes) > 0 && c.swallowed != len(c.source) {
		last := nodes[len(nodes)-1].Kind
		c.template.endsInTag = last != NodeText && last != NodeClass // class="..." ends with a quote
	}
	c.template.Nodes = nodes
	return c.template, nil
}

// Blocks that Blade keeps as written: comments inside them are not removed.
var uncompiledBlocks = [][2]string{{"@verbatim", "@endverbatim"}, {"@php", "@endphp"}}

// stripComments removes {{-- --}} before anything else is compiled, as Blade
// does, so that what surrounds a comment becomes adjacent.
func stripComments(source string) string {
	if !strings.Contains(source, "{{--") {
		return source
	}
	var out strings.Builder
next:
	for i := 0; i < len(source); {
		rest := source[i:]
		if strings.HasPrefix(rest, "{{--") {
			if end := strings.Index(rest[4:], "--}}"); end >= 0 {
				i += end + 8
				continue
			}
		}
		for _, block := range uncompiledBlocks {
			// "@php(...)" is not a block.
			if strings.HasPrefix(rest, block[0]) && !strings.HasPrefix(strings.TrimLeft(rest[len(block[0]):], " \t"), "(") {
				if end := strings.Index(rest, block[1]); end >= 0 {
					out.WriteString(rest[:end+len(block[1])])
					i += end + len(block[1])
					continue next
				}
			}
		}
		out.WriteByte(source[i])
		i++
	}
	return out.String()
}

func trimLeadingNewlines(nodes []Node) []Node {
	if len(nodes) > 0 && nodes[0].Kind == NodeText {
		trimmed := strings.TrimLeft(nodes[0].Text, "\n")
		if trimmed == "" {
			return nodes[1:]
		}
		nodes[0].Text = trimmed
	}
	return nodes
}

// blockEnd is the directive or closing tag that ended a block.
type blockEnd struct {
	name    string
	args    string
	hasArgs bool
	cond    *Expr // the condition of @elseauth and the like
}

type compiler struct {
	source   string
	position int
	text     strings.Builder
	template *Template
	options  Options
	level    int // of nesting, see maxLevel

	swallowed int // position after the last line break that a tag swallowed
}

func (c *compiler) block(closers []string) ([]Node, *blockEnd, error) {
	if c.level += blockLevels; c.level > maxLevel {
		return nil, nil, errTooDeep
	}
	defer func() { c.level -= blockLevels }()
	var nodes []Node

	for c.position < len(c.source) {
		rest := c.source[c.position:]

		switch {
		case strings.HasPrefix(rest, "{{--"):
			return nil, nil, NewError("Unclosed Blade comment")

		case strings.HasPrefix(rest, "{!!"):
			end := closing(rest, 3, "!!}")
			if end < 0 {
				return nil, nil, NewError("Unclosed {!! !!}")
			}
			expr, err := Parse(strings.TrimSpace(rest[3:end]))
			if err != nil {
				return nil, nil, err
			}
			c.flush(&nodes)
			nodes = append(nodes, Node{Kind: NodeEcho, Expression: expr, Raw: true})
			c.position += end + 3

		case strings.HasPrefix(rest, "@{{"):
			c.text.WriteString("{{")
			c.position += 3

		case strings.HasPrefix(rest, "@{!!"):
			c.text.WriteString("{!!")
			c.position += 4

		case strings.HasPrefix(rest, "{{"):
			end := closing(rest, 2, "}}")
			if end < 0 {
				return nil, nil, NewError("Unclosed {{ }}")
			}
			expr, err := Parse(strings.TrimSpace(rest[2:end]))
			if err != nil {
				return nil, nil, err
			}
			c.flush(&nodes)
			nodes = append(nodes, Node{Kind: NodeEcho, Expression: expr, Raw: false})
			c.position += end + 2

		case strings.HasPrefix(rest, "<?=") || hasPHPTag(rest):
			if err := c.phpTag(&nodes); err != nil {
				return nil, nil, err
			}

		case strings.HasPrefix(rest, "<x-"):
			if err := c.component(&nodes); err != nil {
				return nil, nil, err
			}

		case strings.HasPrefix(rest, "</x-"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return nil, nil, NewError("Unclosed component tag")
			}
			name := strings.TrimSpace(rest[:end]) + ">"
			if name == "</x-slot>" || strings.HasPrefix(name, "</x-slot:") {
				name = "</x-slot>"
			}
			if !slices.Contains(closers, name) {
				return nil, nil, NewError(fmt.Sprintf("Unexpected %s", name))
			}
			c.position += end + 1
			c.flush(&nodes)
			return nodes, &blockEnd{name: name}, nil

		case strings.HasPrefix(rest, "@") && c.directiveAllowed():
			end, err := c.directive(&nodes, closers)
			if err != nil {
				return nil, nil, err
			}
			if end != nil {
				c.flush(&nodes)
				return nodes, end, nil
			}

		default:
			c.text.WriteByte(rest[0])
			c.position++
		}
	}

	c.flush(&nodes)
	return nodes, nil, nil
}

// until reads a block that one of closers must end.
func (c *compiler) until(what string, closers ...string) ([]Node, *blockEnd, error) {
	body, end, err := c.block(closers)
	if err != nil {
		return nil, nil, err
	}
	if end == nil {
		return nil, nil, NewError(what + " is not closed")
	}
	return body, end, nil
}

func (c *compiler) flush(nodes *[]Node) {
	if c.text.Len() > 0 {
		*nodes = append(*nodes, Node{Kind: NodeText, Text: c.text.String()})
		c.text.Reset()
	}
}

func (c *compiler) directiveAllowed() bool {
	if c.position == 0 {
		return true
	}
	prev := c.source[c.position-1]
	return !isASCIIWord(prev)
}

func (c *compiler) swallowLineBreak() {
	rest := c.source[c.position:]
	if strings.HasPrefix(rest, "\r\n") {
		c.position += 2
	} else if strings.HasPrefix(rest, "\n") {
		c.position++
	} else {
		return
	}
	c.swallowed = c.position
}

func hasPHPTag(rest string) bool {
	after, ok := strings.CutPrefix(rest, "<?php")
	return ok && (after == "" || strings.ContainsRune(" \t\r\n", rune(after[0])))
}

func (c *compiler) phpTag(nodes *[]Node) error {
	rest := c.source[c.position:]
	echo := strings.HasPrefix(rest, "<?=")
	start := 5
	if echo {
		start = 3
	}
	end := phpEnd(rest, start)
	code, consumed := rest[start:], len(rest)
	if end >= 0 {
		code, consumed = rest[start:end], end+2
	}
	if echo {
		code = "echo " + code
	}
	if err := c.statements(nodes, code); err != nil {
		return err
	}
	c.position += consumed
	c.swallowLineBreak()
	return nil
}

// statements compiles the PHP of @php and <?php ?>.
func (c *compiler) statements(nodes *[]Node, code string) error {
	statements, err := ParseStatements(code)
	if err != nil {
		return err
	}
	for _, s := range statements {
		if s.Use != "" {
			c.addImport(s.As, s.Use)
		}
	}
	c.flush(nodes)
	*nodes = append(*nodes, Node{Kind: NodeStatements, Statements: statements})
	return nil
}

func (c *compiler) addImport(name, class string) {
	if c.template.Imports == nil {
		c.template.Imports = map[string]string{}
	}
	c.template.Imports[name] = class
}

// skipString returns the index after the PHP string that starts at i, or -1.
func skipString(text string, i int) int {
	quote := text[i]
	for j := i + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case quote:
			return j + 1
		}
	}
	return -1
}

// closing finds token after from, skipping PHP strings.
func closing(text string, from int, token string) int {
	for i := from; i < len(text); i++ {
		if strings.HasPrefix(text[i:], token) {
			return i
		}
		if text[i] == '\'' || text[i] == '"' {
			if next := skipString(text, i); next >= 0 {
				i = next - 1
			}
		}
	}
	return -1
}

// phpEnd finds the closing ?> of a PHP tag.
func phpEnd(text string, from int) int {
	for i := from; i < len(text); i++ {
		switch {
		case strings.HasPrefix(text[i:], "?>"):
			return i
		case text[i] == '\'' || text[i] == '"':
			if next := skipString(text, i); next >= 0 {
				i = next - 1
			}
		case strings.HasPrefix(text[i:], "/*"):
			if end := strings.Index(text[i+2:], "*/"); end >= 0 {
				i += end + 3
			}
		case strings.HasPrefix(text[i:], "//") || text[i] == '#':
			// A line comment ends at the line end or at ?>.
			for i+1 < len(text) && text[i+1] != '\n' && !strings.HasPrefix(text[i+1:], "?>") {
				i++
			}
		}
	}
	return -1
}

func (c *compiler) directive(nodes *[]Node, closers []string) (*blockEnd, error) {
	start := c.position
	rest := c.source[start:]
	afterAt := rest[1:]

	escaped := strings.HasPrefix(afterAt, "@")
	nameSource := afterAt
	if escaped {
		nameSource = afterAt[1:]
	}

	nameLen := 0
	for nameLen < len(nameSource) && isASCIIWord(nameSource[nameLen]) {
		nameLen++
	}
	if nameLen == 0 {
		c.text.WriteByte('@')
		c.position++
		return nil, nil
	}

	name := nameSource[:nameLen]
	cursor := start + 1 + nameLen
	if escaped {
		cursor++
		c.text.WriteString(c.source[start+1 : cursor])
		c.position = cursor
		return nil, nil
	}

	spacesLen := 0
	for cursor+spacesLen < len(c.source) && (c.source[cursor+spacesLen] == ' ' || c.source[cursor+spacesLen] == '\t') {
		spacesLen++
	}
	afterSpaces := cursor + spacesLen
	hasParen := afterSpaces < len(c.source) && c.source[afterSpaces] == '('

	// Blade directive names are not case sensitive; custom ones are.
	lower := strings.ToLower(name)
	custom := slices.Contains(c.options.Directives, name)
	condition := slices.Contains(c.options.Conditions, name)
	conditionEnd := false
	if base, ok := strings.CutPrefix(name, "end"); ok && slices.Contains(c.options.Conditions, base) {
		conditionEnd = true
	}
	// A custom condition also has @elsename and @unlessname.
	elseOf, unlessOf := "", ""
	if base, ok := strings.CutPrefix(name, "else"); ok && slices.Contains(c.options.Conditions, base) {
		elseOf = base
	}
	if base, ok := strings.CutPrefix(name, "unless"); ok && slices.Contains(c.options.Conditions, base) {
		unlessOf = base
	}
	if !custom && !condition && !conditionEnd && elseOf == "" && unlessOf == "" && !slices.Contains(knownDirectives, lower) {
		if slices.Contains(unsupportedDirectives, lower) {
			return nil, NewError(fmt.Sprintf(
				"The Blade directive @%s is not supported by this Blade renderer; register it in Env.Directives", name))
		}
		// Not a directive: keep "@name" and compile what follows as usual.
		if hasParen && !slices.Contains(c.template.Literal, name) {
			c.template.Literal = append(c.template.Literal, name)
		}
		c.text.WriteString(c.source[start:cursor])
		c.position = cursor
		return nil, nil
	}

	var args string
	hasArgs := false
	if hasParen {
		closeIdx := matchingParen(c.source[afterSpaces:])
		if closeIdx < 0 {
			return nil, NewError(fmt.Sprintf("Unbalanced parentheses after @%s", name))
		}
		args = c.source[afterSpaces+1 : afterSpaces+closeIdx]
		cursor = afterSpaces + closeIdx + 1
		hasArgs = true
	}

	c.position = cursor
	// Without arguments, spaces after the name belong to what follows.
	if spacesLen == 0 || hasArgs {
		switch lower {
		case "extends", "class", "verbatim", "php":
		default:
			c.swallowLineBreak()
		}
	}

	if custom {
		parsed, err := parseList(args)
		if err != nil {
			return nil, err
		}
		c.flush(nodes)
		*nodes = append(*nodes, Node{Kind: NodeDirective, Name: name, Args: parsed})
		return nil, nil
	}
	if elseOf != "" {
		parsed, err := parseList(args)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(closers, "elseif") {
			return nil, NewError(fmt.Sprintf("Unexpected @%s", name))
		}
		return &blockEnd{name: "elseif", cond: &Expr{Kind: ExprCondition, Name: elseOf, Args: parsed}}, nil
	}
	if condition || unlessOf != "" {
		parsed, err := parseList(args)
		if err != nil {
			return nil, err
		}
		cond := &Expr{Kind: ExprCondition, Name: name, Args: parsed}
		if unlessOf != "" {
			cond.Name = unlessOf
			cond = not(cond)
		}
		c.flush(nodes)
		node, err := c.conditional(cond, "@"+name)
		if err != nil {
			return nil, err
		}
		*nodes = append(*nodes, node)
		return nil, nil
	}

	// Blade has no @elseenv or @elseproduction.
	if base, ok := strings.CutPrefix(lower, "else"); ok && base != "if" && base != "" && base != "env" && base != "production" {
		parsed, err := parseList(args)
		if err != nil {
			return nil, err
		}
		cond, found, err := builtinCondition(base, parsed)
		if err != nil {
			return nil, err
		}
		if found {
			if !slices.Contains(closers, "elseif") {
				return nil, NewError(fmt.Sprintf("Unexpected @%s", name))
			}
			return &blockEnd{name: "elseif", cond: cond}, nil
		}
	}

	end := &blockEnd{name: lower, args: args, hasArgs: hasArgs}
	if conditionEnd || slices.Contains(conditionEnds, lower) {
		end.name = "endif"
	}
	if end.name == "endif" || slices.Contains(blockClosers, end.name) || (lower == "empty" && !hasArgs) {
		if !slices.Contains(closers, end.name) {
			return nil, NewError(fmt.Sprintf("Unexpected @%s", name))
		}
		return end, nil
	}

	return nil, c.statement(nodes, name, lower, args, hasArgs)
}

var (
	// In compiled PHP these all become endif, so Blade lets them close any
	// conditional.
	conditionEnds = []string{
		"endif", "endunless", "endisset", "endempty", "endauth", "endguest", "endenv", "endproduction", "endcan",
		"endcannot", "endcanany",
	}
	blockClosers = []string{
		"else", "elseif", "endforeach", "endforelse", "endfor", "endsection", "stop", "show", "overwrite", "append",
		"endpush", "endprepend", "endonce", "endpushonce", "endprependonce", "case", "default", "endswitch",
		"endwhile", "enderror", "endsession", "endcontext", "endfragment", "endcomponent", "endslot", "endpushif", "elsepushif",
		"elsepush",
	}
	knownDirectives = slices.Concat(conditionEnds, blockClosers, []string{
		"extends", "section", "yield", "parent", "hassection", "sectionmissing", "if", "unless", "isset", "empty",
		"foreach", "forelse", "for", "break", "continue", "include", "includeif", "includewhen", "includeunless",
		"push", "prepend", "stack", "php", "endphp", "verbatim", "endverbatim", "csrf", "method", "lang", "json",
		"class", "checked", "selected", "disabled", "readonly", "required", "inject", "once", "pushonce", "prependonce",
		"auth", "guest", "env", "production", "can", "cannot", "canany", "elseauth", "elseguest", "elsecan",
		"elsecannot", "elsecanany", "switch", "while", "each", "component", "slot", "props", "aware", "error", "use",
		"includefirst", "includeisolated", "style", "bool", "js", "choice", "pushif", "hasstack", "session",
		"fragment", "context",
	})
)

// parentMarker stands for @parent inside a section.
const parentMarker = "\x00@parent\x00"

// statement compiles a directive that opens a block or prints something.
func (c *compiler) statement(nodes *[]Node, name, lower, args string, hasArgs bool) error {
	add := func(node Node) {
		c.flush(nodes)
		*nodes = append(*nodes, node)
	}
	switch lower {
	case "csrf":
		add(Node{Kind: NodeEcho, Raw: true, Expression: &Expr{Kind: ExprCall, Name: "csrf_field"}})
		return nil
	case "parent":
		add(Node{Kind: NodeText, Text: parentMarker})
		return nil
	case "break", "continue":
		node := Node{Kind: NodeBreak}
		if lower == "continue" {
			node.Kind = NodeContinue
		}
		if levels, err := strconv.Atoi(strings.TrimSpace(args)); err == nil {
			if levels > 1 {
				return NewError(fmt.Sprintf("@%s(%d) is not supported: it leaves several loops", name, levels))
			}
		} else if hasArgs {
			cond, err := Parse(args)
			if err != nil {
				return err
			}
			node.Expression = cond
		}
		add(node)
		return nil
	case "verbatim":
		rest := c.source[c.position:]
		end := strings.Index(rest, "@endverbatim")
		if end < 0 {
			return NewError("@verbatim is not closed")
		}
		c.text.WriteString(rest[:end])
		c.position += end + len("@endverbatim")
		return nil
	case "php":
		code := args
		if !hasArgs {
			rest := c.source[c.position:]
			end := strings.Index(rest, "@endphp")
			if end < 0 {
				return NewError("@php is not closed")
			}
			code = rest[:end]
			c.position += end + len("@endphp")
		}
		c.swallowLineBreak()
		return c.statements(nodes, code)
	case "once":
		node := Node{Kind: NodeOnce}
		if hasArgs {
			id, err := Parse(args)
			if err != nil {
				return err
			}
			node.ID = id
		}
		c.flush(nodes)
		body, _, err := c.until("@once", "endonce")
		if err != nil {
			return err
		}
		node.Body = body
		add(node)
		return nil
	case "endphp", "endverbatim":
		return NewError(fmt.Sprintf("Unexpected @%s", name))
	case "auth", "guest", "production":
		if !hasArgs {
			cond, _, err := builtinCondition(lower, nil)
			if err != nil {
				return err
			}
			return c.addConditional(nodes, cond, "@"+name)
		}
	}

	if !hasArgs {
		return NewError(fmt.Sprintf("@%s needs arguments", name))
	}

	switch lower {
	case "if":
		cond, err := Parse(args)
		if err != nil {
			return err
		}
		return c.addConditional(nodes, cond, "@if")
	case "foreach", "forelse":
		return c.loop(nodes, lower, args)
	case "for":
		return c.forLoop(nodes, args)
	case "use":
		return c.addUse(args)
	}

	list, err := parseList(args)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return NewError(fmt.Sprintf("@%s needs arguments", name))
	}
	optional := func(i int) *Expr {
		if i < len(list) {
			return list[i]
		}
		return nil
	}
	// named sets the literal or computed name of a section or stack.
	named := func(node *Node) {
		if s, ok := literalString(list[0]); ok {
			node.Name = s
		} else {
			node.NameExpr = list[0]
		}
	}
	call := func(function string, args ...*Expr) Node {
		return Node{Kind: NodeEcho, Raw: true, Expression: &Expr{Kind: ExprCall, Name: function, Args: args}}
	}
	flag := func(cond *Expr) Node {
		return Node{Kind: NodeIf, Branches: []IfBranch{{Condition: cond, Body: []Node{{Kind: NodeText, Text: lower}}}}}
	}

	if cond, found, err := builtinCondition(lower, list); found {
		if err != nil {
			return err
		}
		return c.addConditional(nodes, cond, "@"+name)
	}

	switch lower {
	case "switch":
		return c.switchBlock(nodes, list[0])
	case "while":
		c.flush(nodes)
		body, _, err := c.until("@while", "endwhile")
		if err != nil {
			return err
		}
		add(Node{Kind: NodeWhile, Expression: list[0], Body: body})
	case "error":
		return c.errorBlock(nodes, list)
	case "session", "context":
		c.flush(nodes)
		body, _, err := c.until("@"+lower, "end"+lower)
		if err != nil {
			return err
		}
		add(Node{Kind: NodeSession, Name: lower, Expression: list[0], Body: body})
	case "fragment":
		c.flush(nodes)
		body, _, err := c.until("@fragment", "endfragment")
		if err != nil {
			return err
		}
		*nodes = append(*nodes, body...)
	case "pushif":
		if len(list) < 2 {
			return NewError("@pushIf needs a condition and a stack name")
		}
		return c.pushIf(nodes, list)
	case "hasstack":
		return c.addConditional(nodes, callExpr("__stack", list...), "@"+name)
	case "component", "slot", "each", "includefirst", "includeisolated":
		return c.viewDirective(nodes, lower, list)
	case "props":
		add(Node{Kind: NodeProps, Expression: list[0]})
	case "aware":
		add(Node{Kind: NodeAware, Expression: list[0]})
	case "style":
		add(Node{Kind: NodeText, Text: `style="`})
		styles := &Expr{Kind: ExprStaticCall, Class: "Arr", Method: "toCssStyles", Args: list}
		add(Node{Kind: NodeEcho, Raw: true, Expression: callExpr("e", styles, literal(BoolVal(false)))})
		add(Node{Kind: NodeText, Text: `"`})
	case "bool":
		add(Node{Kind: NodeEcho, Raw: true, Expression: &Expr{
			Kind: ExprTernary, Cond: list[0], WhenTrue: literal(StrVal("true")), WhenFalse: literal(StrVal("false")),
		}})
	case "js":
		add(Node{Kind: NodeEcho, Raw: true, Expression: &Expr{Kind: ExprStaticCall, Class: "Js", Method: "from", Args: list}})
	case "choice":
		add(Node{Kind: NodeEcho, Raw: true, Expression: callExpr("trans_choice", list...)})
	case "unless":
		return c.addConditional(nodes, &Expr{Kind: ExprNot, Left: list[0]}, "@unless")
	case "isset":
		return c.addConditional(nodes, &Expr{Kind: ExprIsset, Args: list}, "@isset")
	case "empty":
		return c.addConditional(nodes, &Expr{Kind: ExprEmpty, Left: list[0]}, "@empty")
	case "hassection", "sectionmissing":
		cond := callExpr("__section", list...)
		if lower == "sectionmissing" {
			cond = not(cond)
		}
		return c.addConditional(nodes, cond, "@"+name)

	case "extends":
		if s, ok := literalString(list[0]); ok {
			c.template.Extends = stripNamespace(s)
		} else {
			c.template.ExtendsExpr = list[0]
		}
		c.template.ExtendsData = optional(1)

	case "yield":
		node := Node{Kind: NodeYield, Expression: optional(1)}
		named(&node)
		add(node)

	case "stack":
		node := Node{Kind: NodeStack}
		named(&node)
		add(node)

	case "section":
		node := Node{Kind: NodeSection, Expression: optional(1)}
		named(&node)
		if node.Expression == nil {
			c.flush(nodes)
			body, end, err := c.until(fmt.Sprintf("@section(%s)", args), "endsection", "stop", "show", "overwrite", "append")
			if err != nil {
				return err
			}
			node.Body = body
			node.Show = end.name == "show"
			switch end.name {
			case "overwrite":
				node.Mode = SectionOverwrite
			case "append":
				node.Mode = SectionAppend
			}
		}
		add(node)

	case "push", "prepend":
		node := Node{Kind: NodePush, Prepend: lower == "prepend", Expression: optional(1)}
		named(&node)
		if node.Expression == nil {
			c.flush(nodes)
			body, _, err := c.until("@"+lower, "end"+lower)
			if err != nil {
				return err
			}
			node.Body = body
		}
		add(node)

	case "pushonce", "prependonce":
		node := Node{Kind: NodePush, Once: true, Prepend: lower == "prependonce", ID: optional(1)}
		named(&node)
		c.flush(nodes)
		body, _, err := c.until("@"+name, "end"+lower)
		if err != nil {
			return err
		}
		node.Body = body
		add(node)

	case "include", "includeif", "includewhen", "includeunless":
		var cond *Expr
		if lower == "includewhen" || lower == "includeunless" {
			if len(list) < 2 {
				return NewError(fmt.Sprintf("@%s needs a condition and a view", name))
			}
			cond, list = list[0], list[1:]
			if lower == "includeunless" {
				cond = &Expr{Kind: ExprNot, Left: cond}
			}
		}
		node := Node{Kind: NodeInclude, Data: optional(1), IfExists: lower == "includeif"}
		if s, ok := literalString(list[0]); ok {
			node.View = stripNamespace(s)
		} else {
			node.ViewExpr = list[0]
		}
		if cond != nil {
			node = Node{Kind: NodeIf, Branches: []IfBranch{{Condition: cond, Body: []Node{node}}}}
		}
		add(node)

	case "method":
		add(call("method_field", list...))
	case "lang":
		add(call("__", list...))
	case "json":
		if len(list) == 1 {
			list = append(list, &Expr{Kind: ExprLit, Lit: IntVal(15)})
		}
		add(call("json_encode", list[:2]...))
	case "class":
		add(Node{Kind: NodeClass, Expression: list[0]})
	case "checked", "selected", "disabled", "readonly", "required":
		add(flag(list[0]))
	case "inject":
		variable, ok := literalString(list[0])
		if !ok || len(list) != 2 {
			return NewError("@inject needs a variable name and a service name")
		}
		add(Node{Kind: NodeInject, Name: variable, Expression: list[1]})
	default:
		return NewError(fmt.Sprintf("Unexpected @%s", name))
	}
	return nil
}

func (c *compiler) addConditional(nodes *[]Node, cond *Expr, what string) error {
	c.flush(nodes)
	node, err := c.conditional(cond, what)
	if err != nil {
		return err
	}
	*nodes = append(*nodes, node)
	return nil
}

func (c *compiler) conditional(cond *Expr, what string) (Node, error) {
	node := Node{Kind: NodeIf}
	for {
		body, end, err := c.until(what, "endif", "else", "elseif")
		if err != nil {
			return Node{}, err
		}
		node.Branches = append(node.Branches, IfBranch{Condition: cond, Body: body})
		switch end.name {
		case "endif":
			return node, nil
		case "else":
			if node.Otherwise, _, err = c.until("@else", "endif"); err != nil {
				return Node{}, err
			}
			node.HasElse = true
			return node, nil
		}
		if cond = end.cond; cond != nil {
			continue
		}
		if !end.hasArgs {
			return Node{}, NewError("@elseif needs arguments")
		}
		if cond, err = Parse(end.args); err != nil {
			return Node{}, err
		}
	}
}

func (c *compiler) loop(nodes *[]Node, kind, args string) error {
	iterable, keyVar, hasKeyVar, valVar, bindings, err := parseForeach(args)
	if err != nil {
		return err
	}
	node := Node{
		Kind: NodeForeach, Iterable: iterable, KeyVar: keyVar, HasKeyVar: hasKeyVar, ValueVar: valVar,
		Destructure: bindings,
	}
	c.flush(nodes)
	if kind == "foreach" {
		if node.Body, _, err = c.until("@foreach", "endforeach"); err != nil {
			return err
		}
	} else {
		var end *blockEnd
		if node.Body, end, err = c.until("@forelse", "empty", "endforelse"); err != nil {
			return err
		}
		if end.name == "empty" {
			if node.Otherwise, _, err = c.until("@forelse", "endforelse"); err != nil {
				return err
			}
			node.HasElse = true
		}
	}
	*nodes = append(*nodes, node)
	return nil
}

func (c *compiler) forLoop(nodes *[]Node, args string) error {
	tokens, err := lex(args)
	if err != nil {
		return err
	}
	parts, err := forParts(tokens, args)
	if err != nil {
		return err
	}
	node := Node{Kind: NodeFor, Args: parts[0], Step: parts[2]}
	if len(parts[1]) > 0 {
		node.Expression = parts[1][len(parts[1])-1]
	}
	c.flush(nodes)
	if node.Body, _, err = c.until("@for", "endfor"); err != nil {
		return err
	}
	*nodes = append(*nodes, node)
	return nil
}

// component compiles <x-name .../>, <x-name ...>slot</x-name> and <x-slot>.
func (c *compiler) component(nodes *[]Node) error {
	i := c.position + len("<x-")
	src := c.source
	nameEnd := i
	for nameEnd < len(src) && (isASCIIWord(src[nameEnd]) || strings.IndexByte("-.:", src[nameEnd]) >= 0) {
		nameEnd++
	}
	name := src[i:nameEnd]
	if name == "" {
		return NewError("A component tag has no name")
	}
	node := Node{Kind: NodeComponent, Name: name}
	closer := "</x-" + name + ">"
	inline, isSlot := strings.CutPrefix(name, "slot:")
	if isSlot = isSlot || name == "slot"; isSlot {
		node = Node{Kind: NodeSlot, Name: inline}
		if name == "slot" {
			node.Name = ""
		} else if strings.Contains(inline, "-") {
			node.Name = camel(inline)
		}
		closer = "</x-slot>"
	}
	i = nameEnd
	attributes, end, selfClosing, err := c.tagAttributes(i, name)
	if err != nil {
		return err
	}
	node.Attributes = attributes
	if isSlot {
		// <x-slot name="title"> and <x-slot :name="$field">
		if node.Name == "" {
			at := slices.IndexFunc(attributes, func(a Attribute) bool { return a.Name == "name" })
			if at < 0 {
				return NewError("<x-slot> needs a name")
			}
			named := attributes[at]
			switch {
			case named.Expr != nil:
				node.NameExpr = named.Expr
			case len(named.Value) == 1 && named.Value[0].Kind == NodeText:
				node.Name = named.Value[0].Text
			default:
				return NewError("<x-slot> needs a plain name")
			}
			node.Attributes = slices.Delete(attributes, at, at+1)
		}
	}
	c.position = end
	if isSlot {
		c.text.WriteByte(' ') // Laravel leaves a space where a slot tag was
	}
	c.flush(nodes)
	if !selfClosing {
		body, _, err := c.until("<x-"+name+">", closer)
		if err != nil {
			return err
		}
		node.Body = body
	}
	// A line break right after a component or slot is not printed.
	c.swallowLineBreak()
	*nodes = append(*nodes, node)
	return nil
}

// tagAttributes reads the attributes of a component tag from i, and returns the
// position after the tag.
func (c *compiler) tagAttributes(i int, name string) (attributes []Attribute, end int, selfClosing bool, err error) {
	src := c.source
	fail := func(format string) ([]Attribute, int, bool, error) {
		return nil, 0, false, NewError(fmt.Sprintf(format, name))
	}
	space := func() {
		for i < len(src) && strings.IndexByte(" \t\r\n", src[i]) >= 0 {
			i++
		}
	}
	for {
		space()
		rest := src[i:]
		switch {
		case i >= len(src):
			return fail("<x-%s> is not closed")
		case strings.HasPrefix(rest, "/>"):
			return attributes, i + 2, true, nil
		case rest[0] == '>':
			return attributes, i + 1, false, nil
		case strings.HasPrefix(rest, "{{"): // {{ $attributes->merge(...) }}
			closeAt := closing(rest, 2, "}}")
			if closeAt < 0 {
				return fail("Unclosed {{ }} in <x-%s>")
			}
			expr, err := Parse(strings.TrimSpace(rest[2:closeAt]))
			if err != nil {
				return nil, 0, false, err
			}
			attributes = append(attributes, Attribute{Name: "attributes", Expr: expr})
			i += closeAt + 2
			continue
		case strings.HasPrefix(rest, "@class(") || strings.HasPrefix(rest, "@style("):
			attribute, function := "class", "toCssClasses"
			if rest[1] == 's' {
				attribute, function = "style", "toCssStyles"
			}
			open := strings.IndexByte(rest, '(')
			closeAt := matchingParen(rest[open:])
			if closeAt < 0 {
				return fail("Unbalanced parentheses in <x-%s>")
			}
			expr, err := Parse(rest[open+1 : open+closeAt])
			if err != nil {
				return nil, 0, false, err
			}
			attributes = append(attributes, Attribute{Name: attribute, Expr: &Expr{
				Kind: ExprStaticCall, Class: "Arr", Method: function, Args: []*Expr{expr},
			}})
			i += open + closeAt + 1
			continue
		}
		start := i
		for i < len(src) && strings.IndexByte(" \t\r\n=/>", src[i]) < 0 {
			i++
		}
		if i == start {
			return fail("Bad attribute in <x-%s>")
		}
		attr := Attribute{Name: src[start:i]}
		space()
		if i >= len(src) || src[i] != '=' {
			if variable, ok := strings.CutPrefix(attr.Name, ":$"); ok { // :$name
				attr = Attribute{Name: variable, Expr: &Expr{Kind: ExprVar, Name: variable}}
			} else {
				attr.Expr = literal(BoolVal(true))
			}
			attributes = append(attributes, attr)
			continue
		}
		i++
		space()
		if i >= len(src) || (src[i] != '"' && src[i] != '\'') {
			return fail("Attribute values of <x-%s> must be quoted")
		}
		quote := src[i]
		i++
		start = i
		for i < len(src) && src[i] != quote {
			if strings.HasPrefix(src[i:], "{{") {
				if closeAt := closing(src[i:], 2, "}}"); closeAt >= 0 {
					i += closeAt + 1
				}
			}
			i++
		}
		if i >= len(src) {
			return fail("<x-%s> is not closed")
		}
		value := src[start:i]
		i++
		if bound, ok := strings.CutPrefix(attr.Name, ":"); ok && !strings.HasPrefix(bound, ":") {
			expr, err := Parse(value)
			if err != nil {
				return nil, 0, false, err
			}
			attr.Name, attr.Expr = bound, expr
		} else {
			if ok { // ::name is the literal attribute :name
				attr.Name = bound
			}
			inner, err := compile(value, c.level, c.options)
			if err != nil {
				return nil, 0, false, err
			}
			attr.Value = inner.Nodes
		}
		attributes = append(attributes, attr)
	}
}

// parseList parses comma separated directive arguments.
func parseList(source string) ([]*Expr, error) {
	tokens, err := lex(source)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens, source: source}
	var list []*Expr
	for p.pos < len(p.tokens) {
		expr, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		list = append(list, expr)
		if p.pos < len(p.tokens) {
			if err := p.expectOp(","); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

func literalString(e *Expr) (string, bool) {
	if e.Kind == ExprLit && e.Lit.Kind == KindStr {
		return e.Lit.Str, true
	}
	return "", false
}

func isASCIIWord(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// stripNamespace drops a Laravel view namespace such as "mail::".
func stripNamespace(view string) string {
	if _, name, ok := strings.Cut(view, "::"); ok {
		return name
	}
	return view
}

func matchingParen(text string) int {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		case '\'', '"':
			if next := skipString(text, i); next >= 0 {
				i = next - 1
			}
		case '/':
			// Comments may hold quotes and parentheses.
			if strings.HasPrefix(text[i:], "/*") {
				if end := strings.Index(text[i+2:], "*/"); end >= 0 {
					i += end + 3
				}
			} else if strings.HasPrefix(text[i:], "//") && (i == 0 || text[i-1] != ':') {
				if end := strings.IndexByte(text[i:], '\n'); end >= 0 {
					i += end
				}
			}
		}
	}
	return -1
}
