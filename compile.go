package blade

import (
	"fmt"
	"slices"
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
)

// IfBranch pairs a condition expression with its body nodes.
type IfBranch struct {
	Condition *Expr
	Body      []Node
}

// Node is one element in a compiled Blade template.
type Node struct {
	Kind       NodeKind
	Text       string
	Expression *Expr
	Raw        bool
	Branches   []IfBranch
	Otherwise  []Node
	HasElse    bool
	Iterable   *Expr
	KeyVar     string
	HasKeyVar  bool
	ValueVar   string
	Body       []Node
	View       string
	Data       *Expr
	Name       string
	Show       bool
}

// Template is a compiled Blade view.
type Template struct {
	Nodes   []Node
	Extends string // parent view name without its namespace; empty if none
}

var unsupportedDirectives = []string{
	"php", "endphp", "isset", "endisset", "unless", "endunless", "forelse", "empty", "endforelse", "for", "endfor", "while",
	"endwhile", "switch", "case", "break", "continue", "default", "endswitch", "once", "endonce", "push", "endpush",
	"prepend", "endprepend", "stack", "csrf", "method", "auth", "endauth", "guest", "endguest", "can", "cannot", "env",
	"production", "includeIf", "includeWhen", "includeUnless", "includeFirst", "each", "component", "endcomponent",
	"slot", "endslot", "parent", "append", "stop", "overwrite", "lang", "endlang", "json", "class", "style", "checked",
	"selected", "disabled", "readonly", "required", "error", "enderror", "props", "aware", "verbatim", "endverbatim",
	"livewire", "vite", "dd", "dump", "use", "inject", "hasSection", "sectionMissing", "elseunless",
}

// Compile parses a Blade template source into a Template AST.
func Compile(source string) (*Template, error) {
	c := &compiler{source: source}
	nodes, end, err := c.block(nil)
	if err != nil {
		return nil, err
	}
	if end != nil {
		return nil, NewError("Unexpected block terminator")
	}
	if c.extends != "" {
		nodes = trimLeadingNewlines(nodes)
	}
	return &Template{Nodes: nodes, Extends: c.extends}, nil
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

type endKind uint8

const (
	endEndif endKind = iota
	endElseif
	endElse
	endEndforeach
	endEndsection
	endShow
)

type blockEnd struct {
	kind endKind
	args string
}

type compiler struct {
	source   string
	position int
	text     strings.Builder
	extends  string
}

func (c *compiler) block(closers []string) ([]Node, *blockEnd, error) {
	var nodes []Node

	for c.position < len(c.source) {
		rest := c.source[c.position:]

		switch {
		case strings.HasPrefix(rest, "{{--"):
			end := strings.Index(rest, "--}}")
			if end < 0 {
				return nil, nil, NewError("Unclosed Blade comment")
			}
			c.position += end + 4
			c.swallowLineBreak()

		case strings.HasPrefix(rest, "{!!"):
			end := strings.Index(rest, "!!}")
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

		case strings.HasPrefix(rest, "{{"):
			end := strings.Index(rest, "}}")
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
	}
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
	}

	spacesLen := 0
	for cursor+spacesLen < len(c.source) && (c.source[cursor+spacesLen] == ' ' || c.source[cursor+spacesLen] == '\t') {
		spacesLen++
	}
	spaces := c.source[cursor : cursor+spacesLen]
	afterSpaces := cursor + spacesLen

	var args string
	hasArgs := false
	if afterSpaces < len(c.source) && c.source[afterSpaces] == '(' {
		closeIdx := matchingParen(c.source[afterSpaces:])
		if closeIdx < 0 {
			return nil, NewError(fmt.Sprintf("Unbalanced parentheses after @%s", name))
		}
		args = c.source[afterSpaces+1 : afterSpaces+closeIdx]
		cursor = afterSpaces + closeIdx + 1
		hasArgs = true
	}

	if escaped {
		c.text.WriteString(c.source[start+1 : cursor])
		c.position = cursor
		return nil, nil
	}

	known := false
	switch name {
	case "extends", "section", "endsection", "show", "yield", "if", "elseif", "else", "endif", "foreach", "endforeach", "include":
		known = true
	}
	if !known {
		if slices.Contains(unsupportedDirectives, name) {
			return nil, NewError(fmt.Sprintf("The Blade directive @%s is not supported by this Blade renderer", name))
		}
		c.text.WriteString(c.source[start:cursor])
		c.position = cursor
		return nil, nil
	}

	requireArgs := func() (string, error) {
		if !hasArgs {
			return "", NewError(fmt.Sprintf("@%s needs arguments", name))
		}
		return args, nil
	}

	c.position = cursor
	if spacesLen > 0 && !hasArgs {
		c.text.WriteString(spaces)
		c.position = afterSpaces
	} else if name != "extends" {
		c.swallowLineBreak()
	}

	switch name {
	case "extends":
		rawArgs, err := requireArgs()
		if err != nil {
			return nil, err
		}
		view, err := ParseName(rawArgs)
		if err != nil {
			return nil, err
		}
		c.extends = stripNamespace(view)

	case "yield":
		rawArgs, err := requireArgs()
		if err != nil {
			return nil, err
		}
		section, err := ParseName(rawArgs)
		if err != nil {
			return nil, err
		}
		c.flush(nodes)
		*nodes = append(*nodes, Node{Kind: NodeYield, Name: section})

	case "include":
		rawArgs, err := requireArgs()
		if err != nil {
			return nil, err
		}
		view, data, err := ParseInclude(rawArgs)
		if err != nil {
			return nil, err
		}
		c.flush(nodes)
		*nodes = append(*nodes, Node{Kind: NodeInclude, View: stripNamespace(view), Data: data})

	case "section":
		rawArgs, err := requireArgs()
		if err != nil {
			return nil, err
		}
		section, err := ParseName(rawArgs)
		if err != nil {
			return nil, err
		}
		c.flush(nodes)
		body, end, err := c.block([]string{"endsection", "show"})
		if err != nil {
			return nil, err
		}
		if end == nil || (end.kind != endEndsection && end.kind != endShow) {
			return nil, NewError(fmt.Sprintf("@section('%s') is not closed", section))
		}
		*nodes = append(*nodes, Node{Kind: NodeSection, Name: section, Body: body, Show: end.kind == endShow})

	case "foreach":
		rawArgs, err := requireArgs()
		if err != nil {
			return nil, err
		}
		iterable, keyVar, hasKeyVar, valVar, err := ParseForeach(rawArgs)
		if err != nil {
			return nil, err
		}
		c.flush(nodes)
		body, end, err := c.block([]string{"endforeach"})
		if err != nil {
			return nil, err
		}
		if end == nil || end.kind != endEndforeach {
			return nil, NewError("@foreach is not closed")
		}
		*nodes = append(*nodes, Node{
			Kind:      NodeForeach,
			Iterable:  iterable,
			KeyVar:    keyVar,
			HasKeyVar: hasKeyVar,
			ValueVar:  valVar,
			Body:      body,
		})

	case "if":
		rawArgs, err := requireArgs()
		if err != nil {
			return nil, err
		}
		cond, err := Parse(rawArgs)
		if err != nil {
			return nil, err
		}
		c.flush(nodes)
		node, err := c.conditional(cond)
		if err != nil {
			return nil, err
		}
		*nodes = append(*nodes, node)

	case "endif", "endforeach", "endsection", "show", "else", "elseif":
		var end *blockEnd
		switch name {
		case "endif":
			end = &blockEnd{kind: endEndif}
		case "endforeach":
			end = &blockEnd{kind: endEndforeach}
		case "endsection":
			end = &blockEnd{kind: endEndsection}
		case "show":
			end = &blockEnd{kind: endShow}
		case "else":
			end = &blockEnd{kind: endElse}
		case "elseif":
			rawArgs, err := requireArgs()
			if err != nil {
				return nil, err
			}
			end = &blockEnd{kind: endElseif, args: rawArgs}
		}
		if !slices.Contains(closers, name) {
			return nil, NewError(fmt.Sprintf("Unexpected @%s", name))
		}
		return end, nil
	}

	return nil, nil
}

func (c *compiler) conditional(firstCond *Expr) (Node, error) {
	var branches []IfBranch
	var otherwise []Node
	hasElse := false
	cond := firstCond

	for {
		body, end, err := c.block([]string{"endif", "else", "elseif"})
		if err != nil {
			return Node{}, err
		}
		if end == nil {
			return Node{}, NewError("@if is not closed")
		}
		switch end.kind {
		case endEndif:
			branches = append(branches, IfBranch{Condition: cond, Body: body})
			return Node{Kind: NodeIf, Branches: branches, Otherwise: otherwise, HasElse: hasElse}, nil
		case endElse:
			branches = append(branches, IfBranch{Condition: cond, Body: body})
			elseBody, closeEnd, err := c.block([]string{"endif"})
			if err != nil {
				return Node{}, err
			}
			if closeEnd == nil || closeEnd.kind != endEndif {
				return Node{}, NewError("@else is not closed")
			}
			otherwise = elseBody
			hasElse = true
			return Node{Kind: NodeIf, Branches: branches, Otherwise: otherwise, HasElse: hasElse}, nil
		case endElseif:
			branches = append(branches, IfBranch{Condition: cond, Body: body})
			nextCond, err := Parse(end.args)
			if err != nil {
				return Node{}, err
			}
			cond = nextCond
		default:
			return Node{}, NewError("@if is not closed")
		}
	}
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
		}
	}
	return -1
}
