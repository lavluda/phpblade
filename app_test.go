package blade_test

import (
	"strings"
	"testing"

	blade "github.com/lavluda/phpblade"
)

// What a program provides: login state, permissions, the session, class based
// components and objects.

type article struct{ blade.Record }

func (*article) ClassName() string          { return `App\Models\Article` }
func (a *article) InstanceOf(c string) bool { return c == a.ClassName() }

func constant(v blade.Val) blade.Func {
	return func([]blade.Val) (blade.Val, error) { return v, nil }
}

func record(methods map[string]blade.Func) blade.Val {
	return blade.ObjectVal(&blade.Record{Methods: methods})
}

func has(values map[string]string) blade.Val {
	return record(map[string]blade.Func{
		"has": func(a []blade.Val) (blade.Val, error) {
			_, ok := values[a[0].Str]
			return blade.BoolVal(ok), nil
		},
		"get": func(a []blade.Val) (blade.Val, error) { return blade.StrVal(values[a[0].Str]), nil },
	})
}

func appEnv() blade.Env {
	guest := record(map[string]blade.Func{"check": constant(blade.BoolVal(false))})
	return blade.Env{
		Environment: "local",
		Functions: map[string]blade.Func{
			"auth": constant(record(map[string]blade.Func{
				"check": constant(blade.BoolVal(true)),
				"guard": constant(guest),
			})),
			"can":       func(a []blade.Val) (blade.Val, error) { return blade.BoolVal(a[0].Str == "view"), nil },
			"session":   constant(has(map[string]string{"status": "Saved"})),
			"context":   constant(has(map[string]string{"trace": "t1"})),
			`App\money`: constant(blade.StrVal("$1")),
		},
		Constants:  map[string]blade.Val{"LIMIT": blade.IntVal(5), "Plan::$all": blade.StrVal("free")},
		Conditions: map[string]blade.Func{"disk": func(a []blade.Val) (blade.Val, error) { return blade.BoolVal(a[0].Str == "s3"), nil }},
		Statics: map[string]blade.Func{
			"Money::__construct": func(a []blade.Val) (blade.Val, error) {
				return record(map[string]blade.Func{"amount": constant(a[0])}), nil
			},
			"App\\Models\\Article::count": constant(blade.IntVal(3)),
		},
		Components: map[string]blade.Component{
			"greeting": func(attributes blade.Scope) (string, blade.Scope, error) {
				name, err := attributes["name"].ToPHPString()
				return "class.greeting", blade.Scope{"name": blade.StrVal(strings.ToUpper(name))}, err
			},
		},
	}
}

func TestApplicationProvided(t *testing.T) {
	post := &article{blade.Record{Methods: map[string]blade.Func{"title": constant(blade.StrVal("T"))}}}
	check(t, appEnv(), blade.Scope{"post": blade.ObjectVal(post)}, map[string]string{
		`@auth in @else out @endauth`:                                          "in ",
		`@auth('admin') in @elseauth admin2 @else out @endauth`:                "admin2 ",
		`@guest in @else out @endguest`:                                        "out ",
		`@guest('admin') guest @endguest`:                                      "guest ",
		`@can('view', $post) v @elsecan('edit') e @endcan`:                     "v ",
		`@can('edit') e @elsecan('view') v @endcan`:                            "v ",
		`@cannot('edit') no @endcannot`:                                        "no ",
		`@canany(['edit', 'view'], $post) any @endcanany`:                      "any ",
		`@canany(['edit']) any @else none @endcanany`:                          "none ",
		`@env('local') l @endenv`:                                              "l ",
		`@production p @else not @endproduction`:                               "not ",
		`@disk('local') l @elsedisk('s3') s @else o @enddisk`:                  "s ",
		`@unlessdisk('local') not local @enddisk`:                              "not local ",
		`@session('status') {{ $value }} @endsession`:                          "Saved ",
		`@session('nothing') x @endsession.`:                                   ".",
		`@context('trace') {{ $value }} @endcontext`:                           "t1 ",
		`@use(function App\money, 'cash'){{ cash() }}`:                         "$1",
		`@use(const App\LIMIT, 'MAX'){{ MAX }}`:                                "5",
		`{{ Plan::$all }}`:                                                     "free",
		`{{ (new Money(7))->amount() }}`:                                       "7",
		`{{ $post::class }} {{ $post::title() }}`:                              `App\Models\Article T`,
		`@php use App\Models\Article; @endphp{{ Article::count() }}`:           "3",
		`{{ $post instanceof \App\Models\Article ? 'y' : 'n' }}`:               "y",
		`@use('App\Models\Article'){{ $post instanceof Article ? 'y' : 'n' }}`: "y",
		`{{ 'x' instanceof Article ? 'y' : 'n' }}`:                             "n",
		`@php $post->seen = 1; $post->seen++; @endphp{{ $post->seen }}`:        "2",
		`{{ .5 + 1 }}`: "1.5",
	})
}

func TestCommentInDirectiveArguments(t *testing.T) {
	views := blade.MapViews{
		"main": "@include('p', [ // it's a comment (with a parenthesis\n    'v' => 1, /* and ' another ) */\n])",
		"p":    `{{ $v }}`,
	}
	if got := render(t, blade.Env{}, views, nil); got != "1" {
		t.Errorf("got %q", got)
	}
}

func TestClassComponent(t *testing.T) {
	views := blade.MapViews{
		"main":           `<x-greeting name="ada" class="big" />`,
		"class.greeting": `<p {{ $attributes }}>Hello {{ $name }}</p>`,
	}
	if got, want := render(t, appEnv(), views, nil), `<p class="big">Hello ADA</p>`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

type label struct{ blade.Record }

func (*label) String() string { return `"><script>` }

// Values that reach $attributes are escaped, whatever their type.
func TestBoundAttributesAreEscaped(t *testing.T) {
	views := blade.MapViews{
		"main":           `<x-tag :a="$text" :b="$object" :c="[1]" />`,
		"components.tag": `<i {{ $attributes->except('c') }}></i>`,
	}
	data := blade.Scope{"text": blade.StrVal(`"><script>`), "object": blade.ObjectVal(&label{})}
	got := render(t, blade.Env{}, views, data)
	if want := `<i a="&quot;&gt;&lt;script&gt;" b="&quot;&gt;&lt;script&gt;"></i>`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCSRFTokenIsEscaped(t *testing.T) {
	env := blade.Env{Functions: map[string]blade.Func{
		"csrf_token": func([]blade.Val) (blade.Val, error) { return blade.StrVal(`"><script>`), nil },
	}}
	check(t, env, nil, map[string]string{
		`@csrf`: `<input type="hidden" name="_token" value="&quot;&gt;&lt;script&gt;" autocomplete="off">`,
	})
}

func TestClearErrors(t *testing.T) {
	for source, message := range map[string]string{
		`<x-missing-view />`:                           "Unable to locate",
		`<x-slot:a>b</x-slot>`:                         "outside a component",
		`<x-dynamic-component component="../o" />`:     "Invalid component name [../o]",
		`<x-dynamic-component component="o" @a="1" />`: "Invalid attribute name [@a]",
		`@vite('app.js')`:                              "register it in Env.Directives",
		`@php while (true) {} @endphp`:                 "ran too long",
		`@php $f = fn ($f) => $f($f); $f($f); @endphp`: "nested too deeply",
		`{{ match (3) { 1 => 'a' } }}`:                 "Unhandled match",
		`{{ new Missing() }}`:                          "register Missing::__construct",
		`@foreach($a as &$v) @endforeach`:              "by-reference",
		`@php $b = &$a; @endphp`:                       "by-reference",
		`@php $f = function () use (&$n) {}; @endphp`:  "by-reference",
		`@php $f = function (&$n) {}; @endphp`:         "by-reference",
	} {
		_, err := blade.NewRenderer(blade.MapViews{"main": source}, blade.Env{}).Render("main", nil)
		if err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%s: got %v, want %q", source, err, message)
		}
	}
}
