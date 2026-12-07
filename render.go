package blade

import (
	"fmt"
	"maps"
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
}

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
	state := &renderState{sections: make(map[string]string)}
	scope := make(Scope, len(data))
	maps.Copy(scope, data)
	return r.renderView(stripNamespace(view), scope, state)
}

func (r *Renderer) template(name string) (*Template, error) {
	if tpl, ok := r.templates[name]; ok {
		return tpl, nil
	}
	source, ok := r.views.Source(name)
	if !ok {
		return nil, NewError(fmt.Sprintf("View [%s] not found.", name))
	}
	tpl, err := Compile(source)
	if err != nil {
		return nil, NewError(fmt.Sprintf("%s (view %s)", err.Error(), name))
	}
	r.templates[name] = tpl
	return tpl, nil
}

func (r *Renderer) renderView(name string, scope Scope, state *renderState) (string, error) {
	tpl, err := r.template(name)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	if err := r.nodes(tpl.Nodes, scope, state, &out); err != nil {
		return "", NewError(fmt.Sprintf("%s (View: %s)", err.Error(), name))
	}
	if tpl.Extends != "" {
		out.WriteByte('\n')
		parentOut, err := r.renderView(tpl.Extends, scope, state)
		if err != nil {
			return "", err
		}
		out.WriteString(parentOut)
	}
	// PhpEngine::get returns ltrim(ob_get_clean()) for every view, including included ones.
	return strings.TrimLeft(out.String(), " \t\n\r\x00\x0b"), nil
}

func (r *Renderer) nodes(nodes []Node, scope Scope, state *renderState, out *strings.Builder) error {
	for i := range nodes {
		node := &nodes[i]
		switch node.Kind {
		case NodeText:
			out.WriteString(node.Text)

		case NodeEcho:
			val, err := node.Expression.Eval(scope, r.env)
			if err != nil {
				return err
			}
			if val.Kind == KindArray && !node.Raw {
				return NewError("htmlspecialchars(): Argument #1 ($string) must be of type string, array given")
			}
			text, err := val.ToPHPString()
			if err != nil {
				return err
			}
			if node.Raw {
				out.WriteString(text)
			} else {
				out.WriteString(Escape(text))
			}

		case NodeIf:
			matched := false
			for _, branch := range node.Branches {
				val, err := branch.Condition.Eval(scope, r.env)
				if err != nil {
					return err
				}
				if val.IsTruthy() {
					if err := r.nodes(branch.Body, scope, state, out); err != nil {
						return err
					}
					matched = true
					break
				}
			}
			if !matched && node.HasElse {
				if err := r.nodes(node.Otherwise, scope, state, out); err != nil {
					return err
				}
			}

		case NodeForeach:
			val, err := node.Iterable.Eval(scope, r.env)
			if err != nil {
				return err
			}
			if val.Kind != KindArray {
				return NewError("foreach() argument must be of type array|object")
			}
			for _, entry := range val.Array {
				if node.HasKeyVar {
					scope[node.KeyVar] = keyToVal(entry.Key)
				}
				scope[node.ValueVar] = entry.Val
				if err := r.nodes(node.Body, scope, state, out); err != nil {
					return err
				}
			}

		case NodeInclude:
			included := make(Scope, len(scope))
			maps.Copy(included, scope)
			if node.Data != nil {
				val, err := node.Data.Eval(scope, r.env)
				if err != nil {
					return err
				}
				if val.Kind != KindArray {
					return NewError("@include data must be an array")
				}
				for _, entry := range val.Array {
					included[entry.Key.String()] = entry.Val
				}
			}
			rendered, err := r.renderView(node.View, included, state)
			if err != nil {
				return err
			}
			out.WriteString(rendered)

		case NodeSection:
			var captured strings.Builder
			if err := r.nodes(node.Body, scope, state, &captured); err != nil {
				return err
			}
			if _, exists := state.sections[node.Name]; !exists {
				state.sections[node.Name] = captured.String()
			}
			if node.Show {
				out.WriteString(state.sections[node.Name])
			}

		case NodeYield:
			out.WriteString(state.sections[node.Name])
		}
	}
	return nil
}

func keyToVal(k Key) Val {
	if k.IsInt {
		return IntVal(k.Int)
	}
	return StrVal(k.Str)
}
