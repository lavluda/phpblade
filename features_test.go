package blade_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	blade "github.com/lavluda/phpblade"
)

func render(t *testing.T, env blade.Env, views blade.MapViews, data blade.Scope) string {
	t.Helper()
	if env.Now.Time.IsZero() {
		env.Now = blade.DateFromTime(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	}
	out, err := blade.NewRenderer(views, env).Render("main", data)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out
}

// check renders one template per case and compares the output.
func check(t *testing.T, env blade.Env, data blade.Scope, cases map[string]string) {
	t.Helper()
	for source, want := range cases {
		if got := render(t, env, blade.MapViews{"main": source}, data); got != want {
			t.Errorf("%s\n got %q\nwant %q", source, got, want)
		}
	}
}

func pets() blade.Scope {
	return blade.Scope{
		"pets": blade.ValFromAny([]any{
			map[string]any{"name": "Pip", "legs": 4},
			map[string]any{"name": "Bo", "legs": 2},
		}),
		"none":  blade.ValFromAny([]any{}),
		"empty": blade.NullVal(),
		"who":   blade.StrVal("Nia"),
		"n":     blade.IntVal(7),
	}
}

func TestOperators(t *testing.T) {
	check(t, blade.Env{}, pets(), map[string]string{
		`{{ 1 + 2 * 3 }}`:                         "7",
		`{{ (1 + 2) * 3 - $n }}`:                  "2",
		`{{ $n % 4 }}|{{ $n / 2 }}|{{ -$n }}`:     "3|3.5|-7",
		`{{ 'a' . 1 + 2 }}`:                       "a3",
		`{{ ($n > 3 and $n <= 7) ? 'y' : 'n' }}`:  "y",
		`{{ $n < 3 or $who == 'Nia' }}`:           "1",
		`{{ $who <> 'Bo' }}`:                      "1",
		`{{ "Hi $who, {$pets[0]['name']}" }}`:     "Hi Nia, Pip",
		`{{ (float) '2.5' + 1 }}`:                 "3.5",
		`{{ $empty?->name ?? 'nobody' }}`:         "nobody",
		`{{ $empty?->owner()?->name ?? 'none' }}`: "none",
		`{{ $pets[0]->name }}`:                    "Pip",
		`{{ isset($pets[0]->tail) ? 1 : 0 }}`:     "0",
		`{{ count(array(1, 2, 3,)) }}`:            "3",
		`{{ $pets->count() }}|{{ $pets->sortBy('legs')->pluck('name')->implode(', ') }}`: "2|Bo, Pip",
	})
}

func TestPHPBlocks(t *testing.T) {
	check(t, blade.Env{}, pets(), map[string]string{
		"@php\n  // a comment\n  $total = 0;\n  $total += $n;\n@endphp\n{{ $total }}": "7",
		"@php($i = 1)\n{{ $i++ }}{{ ++$i }}":                                          "13",
		`<?php echo 'a ?> b'; ?>|<?= $who ?>|<?= '<i>' ?>`:                            "a ?> b|Nia|<i>",
		`@php echo $n > 5 ? '@{{big}}' : '' @endphp`:                                  "@{{big}}",
		"<?php $x = 2 ?>\nx={{ $x }}":                                                 "x=2",
		`<?xml version="1.0"?>`:                                                       `<?xml version="1.0"?>`,
		"@verbatim{{ raw }} @if@endverbatim":                                          "{{ raw }} @if",
	})
}

func TestLoopsAndConditionals(t *testing.T) {
	check(t, blade.Env{}, pets(), map[string]string{
		`@forelse($pets as $p){{ $loop->iteration }}{{ $p->name }}{{ $loop->last ? '.' : ',' }}@empty none @endforelse`: "1Pip,2Bo.",
		`@forelse($none as $p)x @empty<none>@endforelse`:                                                                "<none>",
		`@for($i = 0; $i < 5; $i++)@continue($i == 1)@break($i == 3){{ $i }}@endfor`:                                    "02",
		`@unless($n > 3)small @else big.@endunless`:                                                                     "big.",
		`@isset($who)yes.@endisset @empty($none)no pets.@endempty`:                                                      "yes. no pets.",
		`@if($n)closed by unless.@endunless`:                                                                            "closed by unless.",
		`@if($n)ok.@endIf`:                                                                                              "ok.",
		`<option @selected($n == 7) @disabled(false)>`:                                                                  "<option selected >",
		`<p @class(['a', 'b' => $n > 3, 'c' => false])>`:                                                                `<p class="a b">`,
	})
}

func TestLayouts(t *testing.T) {
	views := blade.MapViews{
		"base": `<title>@yield('title', 'Home & Co')</title>[@yield(('vars'))]` +
			`@if (View::hasSection('vars'))has.@endif @hasSection('nope')x.@endif` +
			` @section('side')base-side @show{@yield('twice')}@stack('js')`,
		"main": `@extends('site::'.$layout)
@section('title', 'Pets <1>')
@section('vars')v.@endsection
@section('side')@parent+child @endsection
@section('twice')<first>@overwrite
@section('twice')<second>@overwrite
@push('js')<b>@endpush
@prepend('js')<a>@endprepend
`,
	}
	got := render(t, blade.Env{}, views, blade.Scope{"layout": blade.StrVal("base")})
	want := `<title>Pets &lt;1&gt;</title>[v.]has.  base-side +child {<second>}<a><b>`
	if strings.TrimSpace(got) != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestIncludesAndComponents(t *testing.T) {
	views := blade.MapViews{
		"main": `@include('ui::row', ['label' => 'one'])|@includeIf('missing')|@includeWhen($n > 1, 'row', ['label' => 'two'])|` +
			`@include('ro' . 'w', ['label' => $who])|<x-badge />|<x-ui::box.card title="Hi {{ $who }}" :max-size="$n" open>body {{ $who }}</x-ui::box.card>`,
		"row":                 `[{{ $label }}]`,
		"components.badge":    `<em>{{ $brand }}</em>`,
		"components.box.card": `{{ $title }};{{ $maxSize }};{{ $open }};{{ $slot }};{{ isset($who) ? 'leak' : '' }}`,
	}
	env := blade.Env{Shared: blade.Scope{"brand": blade.StrVal("Acme")}}
	got := render(t, env, views, pets())
	want := `[one]||[two]|[Nia]|<em>Acme</em>|Hi Nia;7;1;body Nia;`
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

type greeter struct{}

func (greeter) Property(name string) (blade.Val, bool) {
	return blade.StrVal("prop:" + name), name != "missing"
}

func TestRegistry(t *testing.T) {
	first := func(args []blade.Val) string {
		if len(args) == 0 {
			return ""
		}
		s, _ := args[0].ToPHPString()
		return s
	}
	env := blade.Env{
		Functions: map[string]blade.Func{
			"route":      func(a []blade.Val) (blade.Val, error) { return blade.StrVal("/r/" + first(a)), nil },
			"csrf_token": func([]blade.Val) (blade.Val, error) { return blade.StrVal("tok"), nil },
			"links":      func([]blade.Val) (blade.Val, error) { return blade.HTMLVal("<nav>"), nil },
		},
		Statics: map[string]blade.Func{
			"Auth::guard": func([]blade.Val) (blade.Val, error) {
				return blade.ObjectVal(&blade.Record{Methods: map[string]blade.Func{
					"check": func([]blade.Val) (blade.Val, error) { return blade.BoolVal(true), nil },
				}}), nil
			},
		},
		Constants:  map[string]blade.Val{"APP_NAME": blade.StrVal("Demo")},
		Directives: map[string]blade.Func{"icon": func(a []blade.Val) (blade.Val, error) { return blade.StrVal("<svg " + first(a) + ">"), nil }},
		Conditions: map[string]blade.Func{"editor": func(a []blade.Val) (blade.Val, error) { return blade.BoolVal(first(a) == "yes"), nil }},
		Services:   map[string]blade.Val{`Demo\Texts`: blade.ObjectVal(greeter{})},
	}
	data := blade.Scope{"errors": blade.ErrorBag(map[string][]string{"email": {"Bad email"}})}
	check(t, env, data, map[string]string{
		`{{ route('home') }}`:                    "/r/home",
		`{{ links() }}`:                          "<nav>",
		`{{ \App\Auth::guard('web')->check() }}`: "1",
		`{{ APP_NAME }}`:                         "Demo",
		"@icon('x')\n!":                          "<svg x>!",
		`@editor('yes')E.@endeditor @editor('no')E. @else V.@endeditor`: "E.  V.",
		`@inject('texts', 'Demo\Texts'){{ $texts->title }}`:             "prop:title",
		`@csrf`:          `<input type="hidden" name="_token" value="tok" autocomplete="off">`,
		`@method('PUT')`: `<input type="hidden" name="_method" value="PUT">`,
		`{{ $errors->has('email') }}|{{ $errors->first('email') }}|{{ $errors->any() }}|{{ count($errors->all()) }}`: "1|Bad email|1|1",
		`@foreach($errors->all() as $m){{ $m }}@endforeach`:                                                          "Bad email",
		`@lang('Hello')`: "Hello",
		`@media (max-width: {{ 600 }}px) {} a@b.example @click="go($event)"`: `@media (max-width: 600px) {} a@b.example @click="go($event)"`,
	})
}

func TestFunctionErrorsKeepTheirCause(t *testing.T) {
	cause := errors.New("no such route")
	env := blade.Env{Functions: map[string]blade.Func{"route": func([]blade.Val) (blade.Val, error) { return blade.NullVal(), cause }}}
	_, err := blade.NewRenderer(blade.MapViews{"main": `{{ route('x') }}`}, env).Render("main", nil)
	if !errors.Is(err, cause) {
		t.Fatalf("got %v", err)
	}
}

func TestPHPFunctions(t *testing.T) {
	check(t, blade.Env{}, pets(), map[string]string{
		`{{ number_format(1234567.005, 2) }}|{{ number_format(1.005, 2, ',', '.') }}|{{ round(2.5) }}`: "1,234,567.01|1,01|3",
		`{{ sprintf('%05d %-3s| %.2f %2$s', 42, 'ab', 1.5) }}`:                                         "00042 ab | 1.50 ab",
		`{!! json_encode(['a/b' => "é<", 'n' => [1, 2]]) !!}`:                                          "{\"a\\/b\":\"\\u00e9<\",\"n\":[1,2]}",
		`@json(['q' => '<"']);`: "{\"q\":\"\\u003C\\u0022\"};",
		`{{ rawurlencode('a b+c') }}|{{ urlencode('a b') }}|{{ base64_encode('hi') }}`:                                                "a%20b%2Bc|a+b|aGk=",
		`{{ ucfirst(trim('  word  ')) }}|{{ str_replace(['a', 'b'], ['1', '2'], 'abc') }}|{{ substr('abcdef', -3, 2) }}`:              "Word|12c|de",
		`{{ in_array('Bo', $pets->pluck('name')) }}|{{ Str::after('a/b/c', '/') }}|{{ implode('-', Arr::flatten([[1], [2, [3]]])) }}`: "1|b/c|1-2-3",
		`{{ date('D, j M Y g:i a') }}|{{ date('Y', strtotime('2001-02-03')) }}`:                                                       "Mon, 15 Jun 2026 12:00 pm|2001",
	})
}

func TestPrettyJSON(t *testing.T) {
	check(t, blade.Env{}, nil, map[string]string{
		`{!! json_encode(['u' => 'a/b'], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES) !!}`: "{\n    \"u\": \"a/b\"\n}",
		`{{ 6 & 3 | 8 }}`: "10",
	})
}

func TestDoubleEncoding(t *testing.T) {
	source := `{{ 'a &amp; b &#039; &nosuch; & <' }}`
	check(t, blade.Env{}, nil, map[string]string{source: "a &amp;amp; b &amp;#039; &amp;nosuch; &amp; &lt;"})
	check(t, blade.Env{NoDoubleEncode: true}, nil, map[string]string{source: "a &amp; b &#039; &amp;nosuch; &amp; &lt;"})
}

func TestLiteralDirectiveNamesAreReported(t *testing.T) {
	tpl, err := blade.Compile(`@icon('x') @media (x) {}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tpl.Literal, ","); got != "icon,media" {
		t.Fatalf("got %q", got)
	}
}
