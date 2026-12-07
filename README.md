# phpblade

Renders a subset of [Laravel Blade](https://laravel.com/docs/blade) templates in Go and
evaluates the PHP expressions in them. It is for Go programs that must render the
templates of an existing PHP application without changing them.

```go
views := blade.MapViews{"hello": `Hello {{ $name }}`}
renderer := blade.NewRenderer(views, blade.Env{Now: blade.DateFromTime(time.Now())})
html, err := renderer.Render("hello", blade.Scope{"name": blade.StrVal("Ada")})
```

Import it as `blade "github.com/lavluda/phpblade"`.

## Supported

- `{{ }}` (escaped like PHP `e()`), `{!! !!}`, `{{-- --}}`, `@{{ }}`, `@@`, `@verbatim`
- Layouts: `@extends`, `@section` (block or `@section('name', $value)`), `@endsection`,
  `@stop`, `@show`, `@overwrite`, `@append`, `@parent`, `@yield` (with a default),
  `@hasSection`, `@sectionMissing`, `@push`, `@prepend`, `@pushOnce`, `@prependOnce`,
  `@once`, `@stack`
- `@include`, `@includeIf`, `@includeWhen`, `@includeUnless`, anonymous components
  (`<x-name />`, attributes and the default `$slot`; the view is `components.name`)
- `@if`, `@unless`, `@isset`, `@empty`, `@foreach`, `@forelse` (also
  `as [$a, $b]`), `@for`, `$loop`, `@break`, `@continue`
- `@csrf`, `@method`, `@lang`, `@json`, `@class`, `@checked`, `@selected`, `@disabled`,
  `@readonly`, `@required`, `@inject`
- `@php`, `<?php ?>` and `<?= ?>` with expressions, assignments, `echo` and `use`
  (no PHP control structures)
- PHP expressions: operators, string interpolation, arrays, casts, `isset`, `empty`,
  properties and methods (`->`, `?->`), static calls
- Common PHP string, array, number, date and JSON functions, `_i()` and `__()` through a
  `Translator` you provide, and a few `Str`, `Arr`, `Carbon` and `View` calls
- `Carbon::parse` (a number is a Unix timestamp) and `diffForHumans()` in English,
  through [dromara/carbon](https://github.com/dromara/carbon); it can differ from PHP
  by a unit where February is crossed from the end of January

## Your application's functions

The package knows nothing about your application. Helpers such as `route()`, `asset()`
or `csrf_token()`, facades such as `Session::get()` and custom directives are registered
on `Env`. Closures can capture the current request.

```go
env := blade.Env{
	Now: blade.DateFromTime(time.Now()),
	Functions: map[string]blade.Func{
		"asset": func(args []blade.Val) (blade.Val, error) {
			path, err := args[0].ToPHPString()
			return blade.StrVal("/static/" + path), err
		},
		"csrf_token": func([]blade.Val) (blade.Val, error) { return blade.StrVal(token), nil },
	},
	Statics:    map[string]blade.Func{"Session::has": hasFlash},
	Directives: map[string]blade.Func{"svg": inlineSVG},      // @svg('logo.svg')
	Conditions: map[string]blade.Func{"admin": isAdmin},      // @admin ... @endadmin
	Services:   map[string]blade.Val{"App\\Texts": texts},    // @inject('texts', 'App\Texts')
	Shared:     blade.Scope{"errors": blade.ErrorBag(nil)},   // like View::share
}
```

Check the number of arguments in your own functions: templates can pass any number.

A view that declares its own helper, as in
`if (! function_exists('money')) { function money() {...} }`, compiles, but that PHP is
not run: register `money` in `Functions`.

For values with properties and methods (a model, a paginator, a request) use
`blade.ObjectVal` with your own `Object`, or a `blade.Record` built from maps. A map or
struct passed as data can already be read with `->`. `blade.HTMLVal` marks a string that
`{{ }}` must not escape.

Set `NoDoubleEncode` if your application calls `Blade::withoutDoubleEncoding()`.

A `Renderer` is for one request: do not share it between goroutines.

## Not supported

Among others `@switch`, `@while`, `@auth`, `@can`, `@each`, named slots and
component classes. Compiling such a template returns an error. Like Blade, an unknown
`@name` is printed as text (CSS has many); `Template.Literal` lists the ones followed by
`(`, so you can notice a directive you forgot to register.

## License

MIT
