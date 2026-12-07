package blade_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	blade "github.com/lavluda/phpblade"
)

type formatting struct{}

func (formatting) Translate(message string) string { return message }

func (formatting) TranslateArgs(message string, args ...any) (string, error) {
	return fmt.Sprintf(message, args...), nil
}

func newRenderer(views blade.MapViews) *blade.Renderer {
	now := blade.DateFromTime(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	return blade.NewRenderer(views, blade.Env{Translate: formatting{}, Now: now})
}

func TestEchoEscapeAndRaw(t *testing.T) {
	r := newRenderer(blade.MapViews{
		"test": `{{-- ignored comment --}}<p>{{ $name }}</p><p>{!! $raw !!}</p><p>@{{ lit }}</p><p>@@if(1)</p>`,
	})
	out, err := r.Render("test", blade.Scope{
		"name": blade.StrVal(`Ada <"Lovelace"> & 'Co'`),
		"raw":  blade.StrVal(`<strong>Bold</strong>`),
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	want := `<p>Ada &lt;&quot;Lovelace&quot;&gt; &amp; &#039;Co&#039;</p><p><strong>Bold</strong></p><p>{{ lit }}</p><p>@if(1)</p>`
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestControlFlowIncludeAndExtends(t *testing.T) {
	r := newRenderer(blade.MapViews{
		"layout": `HEAD:@yield('body'):@section('foot')DEFAULT @show:END`,
		"child": `@extends('shop::layout')
@section('body')
@if($show && !empty($items))
@foreach($items as $idx => $item)
[{{ $idx }}:{{ $item['name'] }}]
@endforeach
@elseif($alt)
ALT
@else
NONE
@endif
@include('part', ['label' => $title ?? 'fallback'])
@endsection`,
		"part": `PART({{ $label }})`,
	})

	out, err := r.Render("shop::child", blade.Scope{
		"show": blade.ValFromAny(true),
		"alt":  blade.ValFromAny(false),
		"items": blade.ValFromAny([]any{
			map[string]any{"name": "A"},
			map[string]any{"name": "B"},
		}),
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{"[0:A]", "[1:B]", "PART(fallback)", ":DEFAULT :END"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestCarbonRegexAndFunctions(t *testing.T) {
	r := newRenderer(blade.MapViews{
		"funcs": `{{ date('Y-m-d') }}|{{ \Carbon\Carbon::parse('2026-06-20')->format('d/m/Y') }}|{{ (int) \Carbon\Carbon::now()->diffInDays(\Carbon\Carbon::parse('2026-06-20 12:00:00'), true) }}|{{ preg_replace('/\s+/', '-', 'a   b c') }}|{{ _i('Hello %s', ['Ada']) }}`,
	})
	out, err := r.Render("funcs", blade.Scope{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if want := "2026-06-15|20/06/2026|5|a-b-c|Hello Ada"; out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestRejectsUnsupportedDirectiveAndUndefinedVariable(t *testing.T) {
	r := newRenderer(blade.MapViews{
		"bad_dir": `@switch($x) @endswitch`,
		"bad_var": `{{ $missing }}`,
	})
	if _, err := r.Render("bad_dir", blade.Scope{}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected unsupported directive error, got %v", err)
	}
	if _, err := r.Render("bad_var", blade.Scope{}); err == nil || !strings.Contains(err.Error(), "Undefined variable $missing") {
		t.Fatalf("expected undefined variable error, got %v", err)
	}
	if _, err := r.Render("absent", blade.Scope{}); err == nil || err.Error() != "View [absent] not found." {
		t.Fatalf("expected missing view error, got %v", err)
	}
}

func TestTranslationArguments(t *testing.T) {
	r := newRenderer(blade.MapViews{
		"args": `{{ _i('%s has %s', $name, $pet) }}|{{ _i('%s has %s', [$name, $pet]) }}|` +
			`{{ _i('Hi %s', $name) }}|{{ _i('%d beds', 3) }}|{{ _i('100%', null) }}|{{ __('Hi %s', [$name]) }}`,
	})
	out, err := r.Render("args", blade.Scope{"name": blade.StrVal("Nia"), "pet": blade.StrVal("a newt")})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if want := "Nia has a newt|Nia has a newt|Hi Nia|3 beds|100%|Hi Nia"; out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
