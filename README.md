# phpblade

[![CI](https://github.com/lavluda/phpblade/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/lavluda/phpblade/actions/workflows/test.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/lavluda/phpblade.svg)](https://pkg.go.dev/github.com/lavluda/phpblade)
[![Version](https://img.shields.io/github/v/tag/lavluda/phpblade?label=version&sort=semver)](https://github.com/lavluda/phpblade/tags)
[![Go version](https://img.shields.io/github/go-mod/go-version/lavluda/phpblade)](https://github.com/lavluda/phpblade/blob/main/go.mod)
[![License](https://img.shields.io/github/license/lavluda/phpblade)](https://github.com/lavluda/phpblade/blob/main/LICENSE)
[![Open issues](https://img.shields.io/github/issues/lavluda/phpblade)](https://github.com/lavluda/phpblade/issues)

**Render your existing Laravel Blade templates in Go.**

[Install](#install) · [Quick start](#quick-start) · [Supported](#supported) · [Your application's functions](#your-applications-functions) · [Not supported](#not-supported) · [License](#license)

Renders a subset of [Laravel Blade](https://laravel.com/docs/blade) templates in Go and
evaluates the PHP expressions in them. It is for Go programs that must render the
templates of an existing PHP application without changing them.

## Install

```sh
go get github.com/lavluda/phpblade
```

Requires Go 1.24 or later.

## Quick start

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
  `@pushIf`, `@elsePushIf`, `@elsePush`, `@once`, `@stack`, `@hasStack`, `@fragment`
- `@include`, `@includeIf`, `@includeWhen`, `@includeUnless`, `@includeFirst`,
  `@includeIsolated`, `@each`
- Components: `<x-name>` from `components.name` (also `name/index` and `name/name`),
  `$attributes` (`merge`, `class`, `style`, `only`, `except`, `filter`, `get`, `has`,
  ...), `@props`, `@aware`, `$slot` and named slots (`<x-slot:title>`),
  `<x-dynamic-component>`, `{{ $attributes }}`, `:$name`, `@class` and `@style` in a tag,
  `@component` and `@slot`, and class based components through `Env.Components`
- Control: `@if`, `@unless`, `@isset`, `@empty`, `@switch`, `@foreach`, `@forelse`
  (also `as [$a, $b]`), `@for`, `@while`, `$loop`, `@break`, `@continue`
- `@auth`, `@guest`, `@can`, `@cannot`, `@canany`, `@env`, `@production`, `@session`,
  `@context`, `@error` (see below for what your program provides)
- `@csrf`, `@method`, `@lang`, `@choice`, `@json`, `@js`, `@class`, `@style`, `@checked`,
  `@selected`, `@disabled`, `@readonly`, `@required`, `@bool`, `@inject`, `@use`
- `@php`, `<?php ?>` and `<?= ?>`: expressions, assignments (also to array elements and
  properties), `echo`, `use`, `unset`, `if`, `foreach`, `for`, `while`, `switch`
- PHP expressions: operators, string interpolation, arrays and spread, casts, `isset`,
  `empty`, `match`, closures and `fn`, calling a variable, `instanceof`, `new`,
  properties and methods (`->`, `?->`, `->$name`), static calls
- Common PHP string, array, number, date and JSON functions; Laravel's `__()` with
  `:name` placeholders, `trans_choice()` (English plural rule), `collect()` and the
  usual collection methods, `data_get()`, `blank()`, `optional()`, `Js::from()` and a few
  `Str`, `Arr`, `Carbon` and `View` calls
- `Carbon::parse` (a number is a Unix timestamp) and `diffForHumans()` in English,
  through [dromara/carbon](https://github.com/dromara/carbon); it can differ from PHP
  by a unit where February is crossed from the end of January

The templates in [testdata/laravel](testdata/laravel) render byte for byte as they do
in Laravel 13.49.0, which escapes `@class`, `@style`, `@method` and the objects in
`$attributes->merge()`.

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
	Components: map[string]blade.Component{"avatar": avatar}, // class of <x-avatar>
	Environment: "local",                                     // @env, @production
}
```

Some directives call functions you register in `Functions`:

| Directive | Needs |
|---|---|
| `@auth`, `@guest` | `auth()` returning an object with `check()` (and `guard()`) |
| `@can`, `@cannot`, `@canany` | `can($ability, ...)` |
| `@session`, `@context` | `session()`, `context()` returning objects with `has`, `get` |

Directives of packages, such as `@vite` or `@livewire`, go in `Directives`. A registered
directive or condition replaces the built-in one of the same name. `instanceof` and
`$object::class` need your object to implement `Classed` and `Named`; `new Foo()` calls
the static `Foo::__construct`.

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

A template can change a `blade.Record`, and any object of yours that implements `Settable`,
with `$record->name = ...` or `$record->items->push(...)`. Make a new one for each render,
also for `Env.Shared` and `Env.Services`. If requests share one, they see each other's
changes, and parallel renders can end the program with "concurrent map writes". Plain data
and collections without such objects are safe to share: a template changes only its own copy.

## Not supported

- PHP classes, functions, `try`/`throw`, by-reference variables and named arguments,
  including the PHP part of Livewire Volt files
- `echo` inside a closure
- A block opened in one branch and closed outside it, such as an `@component` inside
  `@if` with its `@endcomponent` after `@endif`
- `@break(2)` and `@continue(2)`, which leave more than one loop
- Plural rules other than English in `trans_choice()`

Compiling such a template returns an error (the plural rule is the exception). When the
view renders, these are errors, as ignoring them would print something wrong:

- sort flags other than 0, the by-reference count of `str_replace()`, and a pattern
  modifier or flag that this package does not know
- a locale argument of `__()` other than `en`, when `Env.Translate` is set
- a date that PHP's `strtotime()` reads and this package does not, such as `1/2/2024` or
  `+1 day`. Text that is not a date, such as `N/A`, gives `false` as in PHP
- views, blocks, expressions or arrays that are nested too deeply (thousands of levels)
- a `push()` whose change would be lost: on a collection captured by a closure, on a
  property that your object does not let templates assign, or on a result such as
  `$groups->first()->push(1);` used as a statement

`push()` changes the variable, array element or property it is called on. A collection is
copied when it is assigned, looped over, or passed to a view or closure. In PHP all of these
are the same object, so after `$b = $a; $b->push(1);` this package leaves `$a` as it was.

Like Blade, an unknown `@name` is printed as text (CSS has many); `Template.Literal` lists the
ones followed by `(`, so you can notice a directive you forgot to register.

There is also a [Rust version](https://github.com/lavluda/phpblade-rs).

## Contributing

Bug reports and pull requests are welcome. For a large change, please
[open an issue](https://github.com/lavluda/phpblade/issues) first. Run `go test ./...` before you send a pull request.

## License

[MIT](https://github.com/lavluda/phpblade/blob/main/LICENSE)
